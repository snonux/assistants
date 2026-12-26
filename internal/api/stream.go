package api

import (
	"context"
	"errors"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gorilla/websocket"

	"git.buetow.org/assistants/internal/chats"
	"git.buetow.org/assistants/internal/sessions"
)

// The origin was checked by auth.Require before the handler runs, with
// the same rule for every route, so the upgrader's own check is off.
var upgrader = websocket.Upgrader{
	ReadBufferSize: 16 << 10, WriteBufferSize: 16 << 10,
	CheckOrigin:       func(*http.Request) bool { return true },
	EnableCompression: true, // a transcript is text: it shrinks to a fraction
}

// maxMessage bounds one client message. Long texts are sent as
// attachments; a message above the bound closes the connection.
const maxMessage = 4 << 20

// clientMessage is what a client sends on the stream.
type clientMessage struct {
	Local bool `json:"local"`
	peer  *chats.Laptop
	turn  *chats.Turn // of a prompt: its place among those of all clients
	Type  string      `json:"type"` // prompt, abort, dialog, ping
	// prompt
	ClientID    string   `json:"client_id"` // the client's own id for this message, echoed in the ack
	Text        string   `json:"text"`
	Attachments []string `json:"attachments"`
	FollowUp    bool     `json:"follow_up"` // queue after the run instead of steering it
	// dialog answers
	ID        string `json:"id"`
	Value     string `json:"value"`
	Confirmed *bool  `json:"confirmed"`
	Cancelled bool   `json:"cancelled"`
}

// stream is the live connection of one client to one chat.
//
// The server first sends the chat as it stands: a "history" record with
// the settled entries, or "resumed" when the client's since (of the
// same epoch) is still covered by the run in flight. Then come the
// events, each wrapped as {"seq":N,"event":{...}}: first those of the
// run in flight that the client has not seen, then live ones.
// docs/API.md has the whole protocol.
func (s *Server) stream(w http.ResponseWriter, r *http.Request) {
	botID, chatID := r.PathValue("bot"), r.PathValue("chat")
	chat, err := s.Chats.Open(botID, chatID)
	if err != nil {
		fail(w, http.StatusNotFound, err)
		return
	}
	since, _ := strconv.ParseInt(r.URL.Query().Get("since"), 10, 64)
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer conn.Close()
	conn.SetReadLimit(maxMessage)

	sub, snap := chat.Subscribe(since, r.URL.Query().Get("epoch"))
	defer sub.Unsubscribe()
	out := make(chan any, 16) // records for this client only
	done := make(chan struct{})
	go s.readClient(conn, chat, out, done)

	first, err := s.opening(chat, snap)
	if err != nil {
		// Closed without an opening, which clients try again. An empty
		// history would replace the conversation on their screens.
		log.Printf("api: reading the history of chat %s: %v", chatID, err)
		return
	}
	if err := wsWrite(conn, first); err != nil {
		return
	}
	for _, ev := range snap.Replay {
		if wsWrite(conn, ev) != nil {
			return
		}
	}
	pump(conn, sub, out, done)
}

// opening builds the first record of a stream. It fails when the chat's
// history is there and cannot be read now.
func (s *Server) opening(chat *chats.Chat, snap chats.Snapshot) (map[string]any, error) {
	botID, chatID := chat.BotID, chat.ID
	rec := map[string]any{"local_tools": true, "type": "resumed", "running": snap.Running, "seq": snap.Seq, "epoch": snap.Epoch}
	if snap.Running {
		rec["run_started"] = snap.Since // for the elapsed timer of a client that joins late
	}
	if snap.Resumed {
		// A resuming client keeps its transcript, but the model may
		// have been changed by another client while it was away.
		rec["model"] = s.modelInEffect(botID, snap.Model, "")
		return rec, nil
	}
	sess, err := s.history(botID, chatID)
	if code := errorCode(err, ""); err != nil && code != "not_found" && code != temporaryEnded {
		return nil, err
	}
	if err != nil {
		// Deleted, or ended, since the stream was asked for: its end
		// comes as an event.
		sess = &sessions.Session{Info: sessions.Info{ID: chatID}}
	}
	entries := sess.Entries
	if snap.Running {
		entries = before(entries, snap.Since, snap.Trimmed)
	} else if began, ok := chat.StartedAfter(snap.At); ok {
		// Another client's message started a run while the file was
		// read: its messages come as events after this.
		entries = before(entries, began, 0)
	}
	if entries == nil {
		entries = []sessions.Entry{}
	}
	nameSenders(entries, chat.Senders())
	rec["type"], rec["chat"], rec["entries"] = "history", s.marked(sess.Info), entries
	rec["client_ids"] = !chat.Temp
	rec["model"] = s.modelInEffect(botID, snap.Model, sess.Info.Model)
	return rec, nil
}

// modelInEffect is the model that answers the chat's next message: the
// running pi's, else the one the chat used last, else the bot's.
func (s *Server) modelInEffect(botID, live, stored string) string {
	if live != "" {
		return live
	}
	if stored != "" && stored != "/" {
		return stored
	}
	if bot, err := s.Bots.Get(botID); err == nil {
		return bot.Model
	}
	return ""
}

// before keeps the entries written before the run in flight began, and
// of the run's own messages the first few that its replay no longer has.
// The others are already in the session file too, but the client gets
// them as events; without this cut it would see them twice.
func before(entries []sessions.Entry, runStart time.Time, trimmed int) []sessions.Entry {
	for i, e := range entries {
		if t, err := time.Parse(time.RFC3339Nano, e.Timestamp); err != nil || t.Before(runStart) {
			continue
		}
		for ; i < len(entries) && trimmed > 0; i++ {
			if entries[i].Type == "message" {
				trimmed--
			}
		}
		return entries[:i]
	}
	return entries
}

// nameSenders puts the client ids on the user messages, as the events
// carry them. A client that was away finds its own messages by them; by
// the text it could not tell its "yes" from another device's.
func nameSenders(entries []sessions.Entry, senders map[chats.Stamp]string) {
	if len(senders) == 0 {
		return
	}
	var at chats.Stamp
	for i := range entries {
		if e := &entries[i]; e.Type == "message" && sessions.Role(e.Message) == "user" {
			at = at.Next(sessions.Stamp(e.Message))
			e.ClientID = senders[at]
		}
	}
}

// pump is the connection's only writer.
func pump(conn *websocket.Conn, sub *chats.Sub, out <-chan any, done <-chan struct{}) {
	// Two pings. The control frame keeps proxies from closing an idle
	// stream. The JSON one is for the client's code, which cannot see
	// control frames: a slow model is silent for minutes, and without a
	// heartbeat a dead connection (a phone back from sleep) looks the same.
	ping := time.NewTicker(25 * time.Second)
	defer ping.Stop()
	for {
		var err error
		select {
		case ev, ok := <-sub.C:
			if !ok {
				// "lagging": reconnect and resume. "deleted": the chat is
				// gone; a temporary chat also ends "expired" or "lost",
				// and comes with a sentence to show.
				closed := map[string]any{"type": "closed", "reason": sub.Reason}
				if sub.Message != "" {
					closed["message"] = sub.Message
				}
				_ = wsWrite(conn, closed)
				return
			}
			err = wsWrite(conn, ev)
		case rec := <-out:
			err = wsWrite(conn, rec)
		case <-ping.C:
			if err = conn.WriteControl(websocket.PingMessage, nil, time.Now().Add(5*time.Second)); err == nil {
				err = wsWrite(conn, map[string]string{"type": "ping"})
			}
		case <-done:
			return
		}
		if err != nil {
			return
		}
	}
}

// readClient handles what the client sends until it disconnects.
func (s *Server) readClient(conn *websocket.Conn, chat *chats.Chat, out chan<- any, done chan struct{}) {
	peer := &chats.Laptop{Out: out, Done: done}
	defer chat.DropLaptop(peer)
	defer close(done)
	reply := func(rec map[string]any) {
		select {
		case out <- rec:
		default: // the client reads nothing; it will notice on its own
		}
	}
	for {
		var msg clientMessage
		if err := conn.ReadJSON(&msg); err != nil {
			return
		}
		switch msg.Type {
		case "prompt", "abort", "local_result", "local_off":
			chat.Observe("client." + msg.Type)
		case "dialog":
			action := "answer"
			if msg.Cancelled {
				action = "cancel"
			} else if msg.Confirmed != nil {
				action = "deny"
				if *msg.Confirmed {
					action = "approve"
				}
			}
			chat.Observe("dialog." + action)
		}
		switch msg.Type {
		case "local_result":
			peer.Result(msg.ID, msg.Value)
			continue
		case "local_off":
			chat.DropLaptop(peer)
			continue
		case "prompt":
			if msg.Local {
				msg.peer = peer
			}
			msg.turn = chat.TakeTurn() // here, where the order is still known
		}
		// Each command runs beside the reader: a prompt's answer from pi
		// can take a while (a dialog first), and an abort must get
		// through meanwhile.
		go func() {
			rec, err := s.clientCommand(chat, &msg)
			if err != nil {
				rec = map[string]any{"type": "error", "code": errorCode(err, "failed"), "message": userMessage(err)}
			}
			if rec != nil {
				if msg.ClientID != "" {
					rec["client_id"] = msg.ClientID
				}
				if kind, ok := rec["type"].(string); ok {
					chat.Observe("server." + kind)
				}
				reply(rec)
			}
		}()
	}
}

// clientCommand runs one message of a client and returns the record to
// answer it with, if any.
func (s *Server) clientCommand(chat *chats.Chat, msg *clientMessage) (map[string]any, error) {
	// Generous: starting pi, reading attachments, and for /compact a
	// summary written by a slow model.
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	switch msg.Type {
	case "prompt":
		defer msg.turn.Done()
		if err := msg.turn.Wait(ctx); err != nil {
			return nil, err
		}
		disposition, err := s.prompt(ctx, chat, msg)
		if err != nil {
			return nil, err
		}
		return map[string]any{"type": "ack", "disposition": disposition}, nil
	case "abort":
		return nil, chat.Abort(ctx)
	case "dialog":
		answer := map[string]any{"id": msg.ID}
		switch {
		case msg.Cancelled:
			answer["cancelled"] = true
		case msg.Confirmed != nil:
			answer["confirmed"] = *msg.Confirmed
		default:
			answer["value"] = msg.Value
		}
		return nil, chat.AnswerDialog(answer)
	case "ping":
		return map[string]any{"type": "pong"}, nil
	}
	return nil, errors.New("Unknown message type " + msg.Type + ".")
}

// prompt delivers a message once. The ack tells the sender what became
// of it: "started" (a run began), "queued" (behind the run in flight),
// "handled" (an extension command took it, no run) or "builtin" (the
// server ran it). A resend with a known client_id is acked again
// without running again, also when the first copy is still on its way
// (chats.Chat.Once).
func (s *Server) prompt(ctx context.Context, chat *chats.Chat, msg *clientMessage) (string, error) {
	return chat.Once(msg.ClientID, func() (string, error) {
		if s.Schedules != nil && len(msg.Attachments) == 0 {
			notice, handled, err := s.Schedules.AnswerMissed(chat.BotID, chat.ID, msg.Text)
			if handled {
				if err == nil {
					chat.Notify(notice)
				}
				return chats.Builtin, err
			}
		}
		handled, err := builtin(ctx, chat, msg.Text)
		if handled {
			return chats.Builtin, err
		}
		if strings.TrimSpace(msg.Text) == "" && len(msg.Attachments) == 0 {
			return "", errors.New("The message is empty.")
		}
		return chat.PromptWithLaptop(ctx, msg.ClientID, msg.Text, msg.Attachments, msg.FollowUp, msg.peer)
	})
}

// Builtins are the slash commands that are pi RPC calls rather than
// prompts. /new and /clear are not run here: a new chat is a new
// session, which the client creates; /clear also deletes the chat it
// was typed in (to the trash, so the client can offer an undo).
var Builtins = []Command{
	{Name: "new", Description: "Start a new chat", Source: "builtin"},
	{Name: "clear", Description: "Clear this conversation and start with a fresh context", Source: "builtin"},
	{Name: "compact", Description: "Summarise the chat so far to free context", Source: "builtin"},
	{Name: "model", Description: "Switch this chat's model", Hint: "provider/id", Source: "builtin"},
	{Name: "thinking", Description: "How much the model reasons before it answers, in this chat", Hint: "off|minimal|low|medium|high", Source: "builtin"},
	{Name: "effort", Description: "The same as /thinking", Hint: "off|minimal|low|medium|high", Source: "builtin"},
	{Name: "name", Description: "Rename this chat", Hint: "title", Source: "builtin"},
}

// builtin runs /compact, /model, /thinking (or /effort) and /name. It reports whether the text
// was one of them.
func builtin(ctx context.Context, chat *chats.Chat, text string) (bool, error) {
	cmd, arg, _ := strings.Cut(strings.TrimSpace(text), " ")
	arg = strings.TrimSpace(arg)
	switch cmd {
	case "/compact":
		return true, chat.Compact(ctx)
	case "/model":
		return true, chat.SetModel(ctx, arg)
	case "/thinking", "/effort":
		return true, chat.SetThinking(ctx, arg)
	case "/name":
		if arg == "" {
			return true, errors.New("Usage: /name title.")
		}
		return true, chat.Rename(ctx, clean(arg, 80))
	}
	return false, nil
}

// writeTimeout is how long one record may take to reach a client. A
// peer that stopped reading (a phone that went away without closing)
// would otherwise hold the handler and its subscription until TCP
// gives up, which can be many minutes.
const writeTimeout = 30 * time.Second

func wsWrite(conn *websocket.Conn, v any) error {
	_ = conn.SetWriteDeadline(time.Now().Add(writeTimeout))
	switch x := v.(type) {
	case map[string]any:
		m := make(map[string]any, len(x)+1)
		for k, val := range x {
			m[k] = val
		}
		m["recorded_at"] = time.Now().UTC()
		v = m
	case map[string]string:
		m := make(map[string]string, len(x)+1)
		for k, val := range x {
			m[k] = val
		}
		m["recorded_at"] = time.Now().UTC().Format(time.RFC3339Nano)
		v = m
	}
	return conn.WriteJSON(v)
}
