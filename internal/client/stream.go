package client

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"git.buetow.org/assistants/internal/bots"
	"git.buetow.org/assistants/internal/sessions"
)

// Record is one record of a chat stream: the opening ("history" or
// "resumed"), a server notice ("error", "closed"), or a pi event with
// its sequence number.
type Record struct {
	EventID    string    `json:"event_id,omitempty"`
	RecordedAt time.Time `json:"recorded_at"`
	RunID      string    `json:"run_id,omitempty"`
	Origin     string    `json:"origin,omitempty"`

	LocalTools bool             `json:"local_tools"`
	CallID     string           `json:"id"`
	Tool       string           `json:"tool"`
	Args       json.RawMessage  `json:"args"`
	Type       string           `json:"type"`
	Running    bool             `json:"running"`
	LastSeq    int64            `json:"-"`
	Chat       ChatInfo         `json:"chat"`
	Entries    []sessions.Entry `json:"entries"`
	ClientIDs  bool             `json:"client_ids"` // history: the entries name the senders
	Message    string           `json:"message"`
	Epoch      string           `json:"epoch"` // opening: the stream's incarnation
	// RunStarted is when the run in flight began (opening, running only).
	RunStarted string `json:"run_started"`
	Model      string `json:"model"` // opening: the model in effect
	// closed: lagging, deleted, expired or lost. With the last two, and
	// with deleted in a temporary chat, Message is the sentence to show.
	Reason string `json:"reason"`
	// ack and error notices that answer a prompt of this client
	ClientID    string `json:"client_id"`
	Disposition string `json:"disposition"` // ack: started, queued, handled, builtin
	Code        string `json:"code"`        // error: busy, stopped, not_found, ...

	Seq   int64           `json:"seq"`
	Event json.RawMessage `json:"event"`
}

// Event is the part of a pi event the Go clients look at.
type Event struct {
	Type    string          `json:"type"`
	Message json.RawMessage `json:"message"`
	Aborted bool            `json:"aborted"`
	Fatal   bool            `json:"fatal"`
	Detail  string          `json:"detail"`
	Model   string          `json:"model"` // model_changed
	// Expires: the "expires" event of a temporary chat, the new moment
	// at which it ends.
	Expires *time.Time `json:"expires"`
	Error   string     `json:"-"`
	Delta   struct {
		Type  string `json:"type"`
		Delta string `json:"delta"`
	} `json:"assistantMessageEvent"`
	ToolName string          `json:"toolName"`
	Args     json.RawMessage `json:"args"`
	IsError  bool            `json:"isError"`
	// extension UI requests
	ID         string   `json:"id"`
	Method     string   `json:"method"`
	Title      string   `json:"title"`
	Options    []string `json:"options"`
	StatusText string   `json:"statusText"`
	NotifyText string   `json:"-"`
}

// PiEvent decodes the record's event; the zero Event if it has none.
func (r *Record) PiEvent() Event {
	var ev Event
	if len(r.Event) == 0 {
		return ev
	}
	_ = json.Unmarshal(r.Event, &ev)
	// "message" is a chat message object in message events and a plain
	// string in error events and notifications.
	var text string
	if json.Unmarshal(ev.Message, &text) == nil {
		ev.Error, ev.NotifyText = text, text
	}
	return ev
}

// Stream is a live connection to one chat.
type Stream struct {
	conn *websocket.Conn
	// wmu serialises writes: gorilla/websocket allows one writer at a
	// time, and a TUI sends prompts, aborts and dialog answers from
	// separate goroutines.
	wmu sync.Mutex
	// Seq is the last event seen and Epoch the stream incarnation it
	// counts in; pass both to Stream again to resume.
	Seq   int64
	Epoch string
}

// Stream connects to a chat. since is 0 for the full history, or the
// last seq seen (with its epoch) to resume after a dropped connection.
func (c *Client) Stream(ctx context.Context, botID, chatID string, since int64, epoch string) (*Stream, error) {
	u := "ws" + strings.TrimPrefix(c.URL, "http") + "/api/bots/" + botID + "/chats/" + chatID +
		"/stream?since=" + strconv.FormatInt(since, 10) + "&epoch=" + url.QueryEscape(epoch)
	conn, resp, err := websocket.DefaultDialer.DialContext(ctx, u, c.header())
	if err != nil {
		if resp != nil {
			return nil, refusedUpgrade(resp)
		}
		return nil, err
	}
	conn.SetReadLimit(64 << 20) // a long history; images are not inline
	return &Stream{conn: conn, Seq: since, Epoch: epoch}, nil
}

// refusedUpgrade is the error of a stream the server would not open.
// Its JSON answer is kept when there is one (gorilla hands over the
// start of the body): the 404 of a temporary chat that has ended says
// so in a sentence.
func refusedUpgrade(resp *http.Response) *Error {
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	e := errorFrom(resp.StatusCode, data)
	var probe struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(data, &probe) != nil || probe.Error == "" {
		e.Message = "websocket refused" // a proxy's page is not worth showing
	}
	return e
}

// Next reads the next record. The server's heartbeat is skipped.
func (s *Stream) Next() (*Record, error) {
	rec, _, err := s.read(0)
	return rec, err
}

// NextRaw is Next that also returns the record's JSON as the server
// sent it, for `ask --jsonl`.
func (s *Stream) NextRaw() (*Record, []byte, error) { return s.read(0) }

// NextIdle is Next that fails with a timeout error when nothing, not
// even the heartbeat, arrives for idle. The server pings every 25 s, so
// a client that hears nothing for a minute treats the link as dead.
func (s *Stream) NextIdle(idle time.Duration) (*Record, error) {
	rec, _, err := s.read(idle)
	return rec, err
}

// read is the shared reader. The deadline is set before every frame,
// so a heartbeat (which is skipped here) keeps the link alive.
func (s *Stream) read(idle time.Duration) (*Record, []byte, error) {
	var rec Record
	var data []byte
	for {
		rec = Record{}
		if idle > 0 {
			_ = s.conn.SetReadDeadline(time.Now().Add(idle))
		}
		_, msg, err := s.conn.ReadMessage()
		if err != nil {
			return nil, nil, err
		}
		if err := json.Unmarshal(msg, &rec); err != nil {
			return nil, nil, err
		}
		data = msg
		if rec.Type != "ping" && rec.Type != "pong" {
			break
		}
	}
	if rec.Type == "history" || rec.Type == "resumed" {
		// In the opening, "seq" is the newest event the server has.
		// The events of a run in flight follow with numbers up to it,
		// so it is not yet where this client stands: had the link
		// dropped during that replay, resuming from it would skip
		// them. With a run in flight the position stays (resumed) or
		// starts over (history), and the events move it.
		rec.LastSeq, rec.Seq = rec.Seq, 0
		switch {
		case !rec.Running:
			s.Seq = rec.LastSeq
		case rec.Type == "history":
			s.Seq = 0
		}
		s.Epoch = rec.Epoch
	} else if rec.Seq > 0 {
		s.Seq = rec.Seq
	}
	if rec.Type == "closed" {
		// A typed error, so that a caller can tell the end of the chat
		// from a lost link and show the server's sentence. For an
		// ordinary chat it reads as it always did.
		return &rec, data, &ClosedError{Reason: rec.Reason, Message: rec.Message}
	}
	return &rec, data, nil
}

// Prompt sends a message with optional attachment ids and returns the
// id it gave the message; the server's ack (or error) carries it back.
func (s *Stream) Prompt(text string, attachments []string) (string, error) {
	return s.PromptAs(bots.NewID(), text, attachments, false)
}

// PromptAs sends a message under a client id of the caller's choice. A
// resend with the same id after a lost connection is not run twice.
// followUp delivers a message sent during a run after the run instead
// of steering it.
func (s *Stream) PromptAs(clientID, text string, attachments []string, followUp bool) (string, error) {
	return clientID, s.write(map[string]any{"type": "prompt", "client_id": clientID, "text": text,
		"attachments": attachments, "follow_up": followUp})
}

// Abort stops the run in flight.
func (s *Stream) Abort() error { return s.write(map[string]any{"type": "abort"}) }

// AnswerDialog answers an extension dialog. answer holds "value",
// "confirmed" or "cancelled".
func (s *Stream) AnswerDialog(id string, answer map[string]any) error {
	answer["type"], answer["id"] = "dialog", id
	return s.write(answer)
}

// write sends one JSON message; see wmu.
func (s *Stream) write(v any) error {
	s.wmu.Lock()
	defer s.wmu.Unlock()
	return s.conn.WriteJSON(v)
}

// Close drops the connection.
func (s *Stream) Close() error { return s.conn.Close() }

func (s *Stream) LaptopPrompt(id, text string, attachments []string) error {
	return s.write(map[string]any{"type": "prompt", "local": true, "client_id": id, "text": text, "attachments": attachments})
}
func (s *Stream) LaptopResult(id, text string) error {
	return s.write(map[string]any{"type": "local_result", "id": id, "value": text})
}
func (s *Stream) LaptopOff() error { return s.write(map[string]any{"type": "local_off"}) }
