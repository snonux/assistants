package pirpc

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakePi replays testdata/transcript.jsonl, the record of a real pi run
// (phase 0 spike). For every command it reads it writes the records pi
// wrote before the next command, with the response id rewritten to the
// id the client used.
func fakePi(t *testing.T, in io.Reader, out io.WriteCloser) {
	t.Helper()
	f, err := os.Open("testdata/transcript.jsonl")
	if err != nil {
		t.Error(err)
		return
	}
	defer f.Close()
	defer out.Close()
	var steps [][]json.RawMessage // steps[i]: output that followed input i
	var kinds []string
	sc := bufio.NewReader(f)
	for {
		line, err := readRecord(sc)
		if err != nil {
			break
		}
		var e struct {
			Dir string          `json:"dir"`
			Rec json.RawMessage `json:"rec"`
		}
		if json.Unmarshal(line, &e) != nil {
			t.Errorf("bad transcript line")
			return
		}
		if e.Dir == "in" {
			var h struct{ Type string }
			_ = json.Unmarshal(e.Rec, &h)
			kinds = append(kinds, h.Type)
			steps = append(steps, nil)
			continue
		}
		steps[len(steps)-1] = append(steps[len(steps)-1], e.Rec)
	}
	cmds := bufio.NewReader(in)
	var lastID any
	for i := range steps {
		line, err := readRecord(cmds)
		if err != nil {
			return
		}
		var got map[string]any
		_ = json.Unmarshal(line, &got)
		if got["type"] != kinds[i] {
			t.Errorf("step %d: got command %v, transcript has %s", i, got["type"], kinds[i])
			return
		}
		// A dialog answer is not a command: the response that follows
		// it still belongs to the command before.
		if kinds[i] != "extension_ui_response" {
			lastID = got["id"]
		}
		for _, rec := range steps[i] {
			rec = rewriteID(rec, lastID)
			if _, err := out.Write(append(rec, '\n')); err != nil {
				return
			}
		}
	}
}

func rewriteID(rec json.RawMessage, id any) json.RawMessage {
	var m map[string]json.RawMessage
	if json.Unmarshal(rec, &m) != nil || string(m["type"]) != `"response"` || id == nil {
		return rec
	}
	m["id"], _ = json.Marshal(id)
	out, _ := json.Marshal(m)
	return out
}

type collector struct {
	mu     sync.Mutex
	events []*Record
	notify chan string
}

func (c *collector) on(r *Record) {
	if r == nil {
		return
	}
	c.mu.Lock()
	c.events = append(c.events, r)
	c.mu.Unlock()
	if r.Type == "agent_settled" || r.Type == "extension_ui_request" {
		c.notify <- r.Type
	}
}

func (c *collector) count(kind string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := 0
	for _, e := range c.events {
		if e.Type == kind {
			n++
		}
	}
	return n
}

func wait(t *testing.T, ch chan string, want string) {
	t.Helper()
	select {
	case got := <-ch:
		if got != want {
			t.Fatalf("got %s, want %s", got, want)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("timeout waiting for %s", want)
	}
}

// The recorded session: state, commands, a text prompt, an image prompt
// (one record of over 64 KB would break a default Scanner; this one is
// small, see TestLargeRecord), a tool run, a handled extension command
// with a dialog, and a steered and aborted run.
func TestTranscript(t *testing.T) {
	cmdR, cmdW := io.Pipe()
	outR, outW := io.Pipe()
	go fakePi(t, cmdR, outW)
	col := &collector{notify: make(chan string, 16)}
	c := New(outR, cmdW, col.on)
	ctx := context.Background()

	st, err := c.GetState(ctx)
	if err != nil || st.Model == nil || st.Model.ID != "gemma4:31b-cloud" {
		t.Fatalf("get_state: %+v %v", st, err)
	}
	if _, err := c.Data(ctx, "get_commands"); err != nil {
		t.Fatal(err)
	}
	if err := c.SetSessionName(ctx, "spike chat"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ { // text, image, web_search
		d, err := c.Prompt(ctx, "x", nil, "")
		if err != nil || d != Started {
			t.Fatalf("prompt %d: %q %v", i, d, err)
		}
		wait(t, col.notify, "agent_settled")
	}
	// An extension command: handled, so no agent_settled may be awaited.
	// Its dialog arrives as an event, and pi answers the prompt only
	// after the dialog is answered, so the prompt runs beside it.
	handled := make(chan string, 1)
	go func() {
		d, _ := c.Prompt(ctx, "/asktest", nil, "")
		handled <- d
	}()
	wait(t, col.notify, "extension_ui_request")
	if err := c.Send(map[string]any{"type": "extension_ui_response", "id": "x", "confirmed": true}); err != nil {
		t.Fatal(err)
	}
	wait(t, col.notify, "extension_ui_request") // the notify that followed
	if d := <-handled; d != Handled {
		t.Fatalf("handled prompt: %q", d)
	}
	if d, _ := c.Prompt(ctx, "sleep", nil, ""); d != Started {
		t.Fatalf("got %q", d)
	}
	if d, _ := c.Prompt(ctx, "also", nil, "steer"); d != Queued {
		t.Fatalf("steer: got %q", d)
	}
	if err := c.Abort(ctx); err != nil {
		t.Fatal(err)
	}
	wait(t, col.notify, "agent_settled")
	if col.count("tool_execution_end") != 2 {
		t.Errorf("tool_execution_end: %d", col.count("tool_execution_end"))
	}
}

func TestLargeRecord(t *testing.T) {
	big := strings.Repeat("A", 3<<20)
	in := `{"type":"message_end","data":"` + big + `"}` + "\r\n" + `{"type":"x","t":"a` + "\u2028" + `b"}` + "\n"
	var got []*Record
	done := make(chan struct{})
	New(strings.NewReader(in), io.Discard, func(r *Record) {
		if r == nil {
			close(done)
			return
		}
		got = append(got, r)
	})
	<-done
	if len(got) != 2 || len(got[0].Raw) < 3<<20 || got[1].Type != "x" {
		t.Fatalf("got %d records", len(got))
	}
	if strings.HasSuffix(string(got[0].Raw), "\r") {
		t.Error("CR not stripped")
	}
}

// A pi that dies fails the calls that wait for it instead of hanging them.
func TestCallFailsWhenStreamEnds(t *testing.T) {
	outR, outW := io.Pipe()
	c := New(outR, io.Discard, func(*Record) {})
	errc := make(chan error, 1)
	go func() {
		_, err := c.Call(context.Background(), map[string]any{"type": "get_state"})
		errc <- err
	}()
	time.Sleep(20 * time.Millisecond)
	outW.Close()
	if err := <-errc; err != ErrClosed {
		t.Fatalf("got %v", err)
	}
	if _, err := c.Call(context.Background(), map[string]any{"type": "x"}); err != ErrClosed {
		t.Fatalf("after close: %v", err)
	}
}
