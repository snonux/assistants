//go:build e2e

// Package botrun drives one prompt of a bot on a running pod and
// gathers what the browser checks need of it: the tool results, the
// confirmations that were raised (and answers them over REST, as a
// client would), the files named in the results, and how many model
// requests the run took. It is shared by the end-to-end checks (e2e)
// and the acceptance suite of the browser tool (e2e/browsertasks).
package botrun

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/snonux/assistants/internal/client"
)

// Pod is the server under test.
type Pod struct {
	URL, Token string
	C          *client.Client
}

// Do makes one API request with the password and returns the status
// and the body, decoded into out when out is given.
func (p *Pod) Do(method, path string, body, out any) (int, []byte, error) {
	var rd io.Reader
	if body != nil {
		data, _ := json.Marshal(body)
		rd = bytes.NewReader(data)
	}
	req, err := http.NewRequest(method, p.URL+path, rd)
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("X-Assistants-Token", p.Token)
	resp, err := (&http.Client{Timeout: time.Minute}).Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	if out != nil {
		if err := json.Unmarshal(data, out); err != nil {
			return resp.StatusCode, data, fmt.Errorf("%s %s: %d: %w", method, path, resp.StatusCode, err)
		}
	}
	return resp.StatusCode, data, nil
}

// File is an entry of a result's details.images or details.files.
type File struct {
	Path string `json:"path"`
	Name string `json:"name"`
}

// Confirm is a question the browser raised, and what was answered.
type Confirm struct {
	ID     string `json:"id"`
	Kind   string `json:"kind"`
	Text   string `json:"text"`
	Answer string `json:"-"` // what this client said: yes, no, or "" for nothing
	Closed string `json:"-"` // how the server said it ended
}

// Run is the outcome of one prompt.
type Run struct {
	Text     string    // the assistant's text
	Tools    []string  // the tools it called, in order
	Results  []string  // their results' texts
	Confirms []Confirm // the confirmations raised
	Images   []File
	Files    []File
	Status   []string // the status lines shown while it worked
	Requests int      // model requests: the assistant messages of the run
	Err      string   // an error event, if one came
	Aborted  bool
	// Stream is every record's event as it came: for checks that scan
	// all a client was sent.
	Stream [][]byte
}

// event is the part of a stream event this package reads.
type event struct {
	Type, ToolName, Method, StatusText string
	Aborted                            bool
	ID, Kind, Text, Answer             string
	AssistantMessageEvent              struct{ Type, Delta string }
	Message                            struct{ Role string }
	Result                             struct {
		Content []struct{ Type, Text string }
		Details struct {
			Images []File
			Files  []File
		}
	}
}

// Talk sends one prompt in a chat and follows the run to its end.
// answer is asked for every confirmation: "yes" or "no" is posted to
// the server, "" leaves the question to expire.
func (p *Pod) Talk(ctx context.Context, botID, chatID, prompt string, answer func(Confirm) string) (Run, error) {
	return p.TalkCapped(ctx, botID, chatID, prompt, answer, 0)
}

// TalkCapped is Talk that stops the run once it has made max model
// requests (0: no cap): a model that goes in circles must not spend a
// suite's budget.
func (p *Pod) TalkCapped(ctx context.Context, botID, chatID, prompt string, answer func(Confirm) string, max int) (Run, error) {
	return p.TalkWith(ctx, botID, chatID, prompt, nil, answer, max)
}

// TalkWith is TalkCapped with uploads attached to the prompt, the way
// a client attaches them: the server then copies each into the bot's
// own directory and names that copy to the model. A path written into
// the prompt by hand would name a place the bot's user cannot read.
func (p *Pod) TalkWith(ctx context.Context, botID, chatID, prompt string, attachments []string, answer func(Confirm) string, max int) (Run, error) {
	var r Run
	stopped := false
	s, err := p.C.Stream(ctx, botID, chatID, 0, "")
	if err != nil {
		return r, err
	}
	defer s.Close()
	go func() { <-ctx.Done(); s.Close() }()
	for {
		rec, err := s.Next()
		if err != nil {
			return r, fmt.Errorf("stream: %w (tools so far: %v)", err, r.Tools)
		}
		switch rec.Type {
		case "history", "resumed":
			if _, err := s.Prompt(prompt, attachments); err != nil {
				return r, err
			}
			continue
		case "error":
			r.Err = rec.Message
			return r, nil
		}
		r.Stream = append(r.Stream, rec.Event)
		var ev event
		_ = json.Unmarshal(rec.Event, &ev)
		if done := p.take(&r, &ev, botID, chatID, answer); done {
			return r, nil
		}
		if max > 0 && r.Requests >= max && !stopped {
			stopped = true
			_ = s.Abort()
		}
	}
}

// take books one event; it reports whether the run is over.
func (p *Pod) take(r *Run, ev *event, botID, chatID string, answer func(Confirm) string) bool {
	switch ev.Type {
	case "message_update":
		if ev.AssistantMessageEvent.Type == "text_delta" {
			r.Text += ev.AssistantMessageEvent.Delta
		}
	case "message_end":
		if ev.Message.Role == "assistant" {
			r.Requests++
		}
	case "tool_execution_start":
		r.Tools = append(r.Tools, ev.ToolName)
	case "tool_execution_end":
		for _, c := range ev.Result.Content {
			r.Results = append(r.Results, c.Text)
		}
		r.Images = append(r.Images, ev.Result.Details.Images...)
		r.Files = append(r.Files, ev.Result.Details.Files...)
	case "extension_ui_request":
		if ev.Method == "setStatus" && ev.StatusText != "" {
			r.Status = append(r.Status, ev.StatusText)
		}
	case "browser_confirm":
		c := Confirm{ID: ev.ID, Kind: ev.Kind, Text: ev.Text}
		if answer != nil {
			c.Answer = answer(c)
		}
		if c.Answer != "" {
			path := "/api/bots/" + botID + "/chats/" + chatID + "/confirmations/" + c.ID
			if code, body, err := p.Do("POST", path, map[string]string{"answer": c.Answer}, nil); err != nil || code != http.StatusOK {
				r.Err = fmt.Sprintf("answering the confirmation: %d %s %v", code, body, err)
			}
		}
		r.Confirms = append(r.Confirms, c)
	case "browser_confirm_closed":
		for i := range r.Confirms {
			if r.Confirms[i].ID == ev.ID {
				r.Confirms[i].Closed = ev.Answer
			}
		}
	case "agent_settled":
		r.Aborted = ev.Aborted
		return true
	}
	return false
}

// Yes answers every confirmation with yes.
func Yes(Confirm) string { return "yes" }
