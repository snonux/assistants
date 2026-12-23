package direct

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"git.buetow.org/assistants/internal/workspace"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (fn roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return fn(r) }

type sent struct {
	ToolChoice string    `json:"tool_choice"`
	Messages   []message `json:"messages"`
}

// provider plays the replies in order, the last one for ever, and keeps
// the requests.
func provider(t *testing.T, status int, replies ...string) *[]sent {
	t.Helper()
	old := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = old })
	requests := &[]sent{}
	http.DefaultTransport = roundTrip(func(r *http.Request) (*http.Response, error) {
		var q sent
		if err := json.NewDecoder(r.Body).Decode(&q); err != nil {
			t.Error(err)
		}
		*requests = append(*requests, q)
		body := replies[min(len(*requests), len(replies))-1]
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	return requests
}

func says(text, finish string) string {
	return fmt.Sprintf("data: {\"choices\":[{\"delta\":{\"content\":%q},\"finish_reason\":%q}]}\n\ndata: [DONE]\n", text, finish)
}

type fakeCall struct{ name, args string }

// calls is a reply with text and tool calls. The IDs repeat in every
// round, as some models number them.
func calls(text string, list ...fakeCall) string {
	var parts []string
	for i, c := range list {
		parts = append(parts, fmt.Sprintf(`{"index":%d,"id":"call_%d","function":{"name":%q,"arguments":%q}}`, i, i, c.name, c.args))
	}
	return fmt.Sprintf("data: {\"choices\":[{\"delta\":{\"content\":%q,\"tool_calls\":[%s]},\"finish_reason\":\"tool_calls\"}]}\n\ndata: [DONE]\n", text, strings.Join(parts, ","))
}

func laptop(t *testing.T) (*Local, string) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	dir := t.TempDir()
	files, err := workspace.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(files.Close)
	return &Local{Files: files, Activity: func(string) {}}, dir
}

func complete(local *Local) (string, error) {
	var b strings.Builder
	err := Complete(context.Background(), Request{Key: "key", Model: "p/m", Prompt: "question", Local: local}, func(s string) { b.WriteString(s) })
	return b.String(), err
}

var write = fakeCall{"local_write", `{"path":"changed.txt","content":"new"}`}

func TestExcessAndUnknownCalls(t *testing.T) {
	many := make([]fakeCall, 40)
	for i := range many {
		many[i] = fakeCall{"local_list", `{"path":"."}`}
	}
	for name, c := range map[string]struct {
		calls []fakeCall
		want  string // in the last call's result
	}{
		"nine at once":    {many[:9], "changed.txt"},
		"over the total":  {many, "Not run"},
		"unknown tool":    {[]fakeCall{{"local_find", `{"path":"."}`}}, "local_search"},
		"no object":       {[]fakeCall{{"local_list", `[]`}}, "parameters"},
		"null":            {[]fakeCall{{"local_list", `null`}}, "parameters"},
		"impossible name": {[]fakeCall{{"functions.local list", `{"path":"."}`}}, "local_search"},
		"broken JSON":     {[]fakeCall{{"local_list", `{"path":`}}, "not valid JSON"},
	} {
		t.Run(name, func(t *testing.T) {
			local, dir := laptop(t)
			requests := provider(t, 200, calls("", write), calls("", c.calls...), says("done", "stop"))
			text, err := complete(local)
			if err != nil || text != "done" {
				t.Fatalf("answer %q, %v", text, err)
			}
			if data, _ := os.ReadFile(filepath.Join(dir, "changed.txt")); string(data) != "new" {
				t.Fatal("not written")
			}
			messages := (*requests)[2].Messages
			if got := messages[len(messages)-1].Content; !strings.Contains(got, c.want) {
				t.Errorf("result %q, want %q", got, c.want)
			}
			checkPairs(t, messages)
		})
	}
}

// checkPairs: a provider refuses a history in which a call has no result
// of its own, or arguments that are not JSON.
func checkPairs(t *testing.T, messages []message) {
	t.Helper()
	open, used := map[string]bool{}, map[string]bool{}
	for _, m := range messages {
		for _, c := range m.Calls {
			var args map[string]any
			if used[c.ID] || json.Unmarshal([]byte(c.Function.Arguments), &args) != nil || args == nil || strings.ContainsAny(c.Function.Name, ". ") {
				t.Errorf("call sent back: %+v", c)
			}
			open[c.ID], used[c.ID] = true, true
		}
		if m.Role == "tool" {
			if !open[m.CallID] {
				t.Errorf("result without a call: %+v", m)
			}
			delete(open, m.CallID)
		}
	}
	if len(open) != 0 {
		t.Errorf("calls without a result: %v", open)
	}
}

func TestRoundLimitAsksForAnswer(t *testing.T) {
	local, _ := laptop(t)
	replies := []string{calls("", write)}
	for len(replies) < maxRounds-1 {
		replies = append(replies, calls("", fakeCall{"local_list", `{"path":"."}`}))
	}
	requests := provider(t, 200, append(replies, says("final", "stop"))...)
	text, err := complete(local)
	if err != nil || text != "final" || len(*requests) != maxRounds {
		t.Fatalf("%q, %v after %d requests", text, err, len(*requests))
	}
	for i, r := range *requests {
		if last := i == maxRounds-1; (r.ToolChoice == "none") != last {
			t.Errorf("request %d: tool_choice %q", i, r.ToolChoice)
		}
	}
	// A model that goes on calling is stopped, and the caller can tell
	// the user what was changed.
	local, _ = laptop(t)
	provider(t, 200, calls("", write), calls("", fakeCall{"local_list", `{"path":"."}`}))
	if _, err := complete(local); err == nil || len(local.Changed) != 1 || local.Changed[0] != "changed.txt" {
		t.Fatalf("%v, changed %v", err, local.Changed)
	}
}

func TestStepsAreSeparated(t *testing.T) {
	local, _ := laptop(t)
	list := fakeCall{"local_list", `{"path":"."}`}
	provider(t, 200, calls("Let me look.", list), says("One file.", "stop"))
	if text, err := complete(local); err != nil || text != "Let me look.\n\nOne file." {
		t.Errorf("%q, %v", text, err)
	}
	provider(t, 200, calls("Let me look.", list), calls("", list), says("One file.", "stop"))
	if text, err := complete(local); err != nil || text != "Let me look.\n\nOne file." {
		t.Fatalf("%q, %v", text, err)
	}
	provider(t, 200, calls("", list), says("One file.", "stop"))
	if text, err := complete(local); err != nil || text != "One file." {
		t.Fatalf("%q, %v", text, err)
	}
	// Some models send a line break before they call a tool.
	provider(t, 200, calls("\n", list), says("  - One file.", "stop"))
	if text, err := complete(local); err != nil || text != "  - One file." {
		t.Fatalf("%q, %v", text, err)
	}
}

// White space is no answer: kept as a turn it would be empty, which the
// server refuses to import.
func TestBlankAnswerIsNone(t *testing.T) {
	for finish, want := range map[string]string{"stop": "no text", "length": "length limit"} {
		provider(t, 200, says(" \n", finish))
		if _, err := complete(nil); err == nil || errors.Is(err, ErrCut) || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", finish, err)
		}
	}
}

func TestCutAnswer(t *testing.T) {
	for finish, want := range map[string]string{"length": "length limit", "content_filter": "filter"} {
		provider(t, 200, says("half", finish))
		text, err := complete(nil)
		if text != "half" || !errors.Is(err, ErrCut) || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %q, %v", finish, text, err)
		}
		provider(t, 200, says("", finish))
		if _, err := complete(nil); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s without text: %v", finish, err)
		}
	}
	for _, finish := range []string{"", "stop"} {
		provider(t, 200, says("whole", finish))
		if text, err := complete(nil); err != nil || text != "whole" {
			t.Errorf("%q: %q, %v", finish, text, err)
		}
	}
}

func TestFailureSaysWhatToDo(t *testing.T) {
	for status, want := range map[int]string{
		400: "direct_model", 401: "OPENROUTER_API_KEY", 402: "credit", 404: "direct_model",
		429: "Wait", 502: "later", 418: "418",
	} {
		provider(t, status, `{"error":{"message":"private"}}`)
		if _, err := complete(nil); err == nil || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), "private") {
			t.Errorf("%d: %v", status, err)
		}
	}
	// The same after the answer has begun, where the status was 200.
	for code, want := range map[string]string{"429": "Wait", "402": "credit", `"429"`: "stream failed", "200": "stream failed", "null": "stream failed"} {
		provider(t, 200, `data: {"error":{"code":`+code+`,"message":"private"},"choices":[]}`+"\n")
		if _, err := complete(nil); err == nil || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), "private") {
			t.Errorf("%s in the stream: %v", code, err)
		}
	}
}

func TestOnlySilenceIsLimited(t *testing.T) {
	old := silenceLimit
	t.Cleanup(func() { silenceLimit = old })
	silenceLimit = 150 * time.Millisecond

	stream := func(pause time.Duration) roundTrip {
		return func(r *http.Request) (*http.Response, error) {
			pr, pw := io.Pipe()
			context.AfterFunc(r.Context(), func() { pw.CloseWithError(r.Context().Err()) })
			go func() {
				for range 10 {
					time.Sleep(pause)
					fmt.Fprint(pw, ": OPENROUTER PROCESSING\n\n")
				}
				fmt.Fprint(pw, says("slow", "stop"))
				pw.Close()
			}()
			return &http.Response{StatusCode: 200, Body: pr}, nil
		}
	}
	provider(t, 200, "") // restores the transport
	http.DefaultTransport = stream(30 * time.Millisecond)
	if text, err := complete(nil); err != nil || text != "slow" {
		t.Errorf("a slow answer: %q, %v", text, err)
	}
	http.DefaultTransport = stream(time.Second)
	if _, err := complete(nil); err == nil || errors.Is(err, context.Canceled) || !strings.Contains(err.Error(), "nothing") {
		t.Errorf("silence in the stream: %v", err)
	}
	http.DefaultTransport = roundTrip(func(r *http.Request) (*http.Response, error) {
		<-r.Context().Done()
		return nil, r.Context().Err()
	})
	if _, err := complete(nil); err == nil || !strings.Contains(err.Error(), "nothing") {
		t.Errorf("no response: %v", err)
	}
}
