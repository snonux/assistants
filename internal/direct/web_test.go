package direct

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"reflect"
	"strings"
	"testing"
)

// webProvider refuses tools as OpenRouter does for a model without them.
func webProvider(t *testing.T, status int) *[]map[string]any {
	t.Helper()
	provider(t, 200, "") // restores the transport
	var requests []map[string]any
	http.DefaultTransport = roundTrip(func(r *http.Request) (*http.Response, error) {
		var q map[string]any
		_ = json.NewDecoder(r.Body).Decode(&q)
		requests = append(requests, q)
		code := 200
		if q["tools"] != nil {
			code = status
		}
		return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(says("found", "stop")))}, nil
	})
	return &requests
}

func ask(web bool) (string, error) {
	var b strings.Builder
	err := Complete(context.Background(), Request{Key: "k", Model: "p/m", Prompt: "q", Web: web}, func(s string) { b.WriteString(s) })
	return b.String(), err
}

func system(q map[string]any) string {
	return q["messages"].([]any)[0].(map[string]any)["content"].(string)
}

func TestWebTools(t *testing.T) {
	requests := webProvider(t, 200)
	if text, err := ask(true); err != nil || text != "found" {
		t.Fatal(text, err)
	}
	raw, _ := json.Marshal((*requests)[0]["tools"])
	if !strings.Contains(string(raw), "openrouter:web_search") || !strings.Contains(string(raw), "openrouter:web_fetch") || !strings.Contains(system((*requests)[0]), "web_fetch") {
		t.Errorf("request %s", raw)
	}
	if _, err := ask(false); err != nil || (*requests)[1]["tools"] != nil || !strings.Contains(system((*requests)[1]), "no web access") {
		t.Errorf("a bot without the web: %v %v", (*requests)[1], err)
	}
	// Told only that there is no web, a model described the page it was
	// asked to open from memory, with an address it had made up.
	if !strings.Contains(system((*requests)[1]), "Never make up what a page says") {
		t.Errorf("a bot without the web may invent pages: %s", system((*requests)[1]))
	}
}

// The app sends the same tools, compared with the same file: what the live
// test (web_live_test.go) shows of them holds for both clients.
func TestWebToolsAreTheSharedOnes(t *testing.T) {
	raw, err := os.ReadFile("../../testdata/direct_web.json")
	if err != nil {
		t.Fatal(err)
	}
	var want, got any
	mine, _ := json.Marshal(webTools())
	if json.Unmarshal(raw, &want) != nil || json.Unmarshal(mine, &got) != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("sends %s, testdata/direct_web.json has %s", mine, raw)
	}
}

func TestModelWithoutTools(t *testing.T) {
	requests := webProvider(t, 404)
	if text, err := ask(true); err != nil || text != "found" || len(*requests) != 2 {
		t.Fatalf("%q, %v after %d requests", text, err, len(*requests))
	}
	if !strings.Contains(system((*requests)[1]), "no web access") {
		t.Error("the model still believes that it has the web")
	}
	requests = webProvider(t, 402) // no credit: not a matter of the tools
	if _, err := ask(true); err == nil || len(*requests) != 1 {
		t.Errorf("%v after %d requests", err, len(*requests))
	}
}

func TestStepsAroundWebCalls(t *testing.T) {
	piece := func(s string) string { return `data: {"choices":[{"delta":{"content":"` + s + `"}}]}` + "\n" }
	const pause, done = ": OPENROUTER PROCESSING\n", "data: [DONE]\n"
	for stream, want := range map[string]string{
		piece("Let me look:") + pause + piece("Found it."): "Let me look:\n\nFound it.",
		piece("Let me look:") + piece("Found it."):         "Let me look:Found it.",
		piece("Version 1.") + pause + piece("5 is out."):   "Version 1.5 is out.",
		piece("One.") + pause + piece(" Two."):             "One. Two.",
		piece("wo") + pause + piece("rd"):                  "word",
		pause + piece("First"):                             "First",
	} {
		var b strings.Builder
		if err := streamReply(strings.NewReader(stream+done), func(s string) { b.WriteString(s) }, &message{}); err != nil || b.String() != want {
			t.Errorf("%q, want %q (%v)", b.String(), want, err)
		}
	}
}
