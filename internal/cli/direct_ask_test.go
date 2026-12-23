package cli

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

// openRouter answers Direct requests with status and body.
func openRouter(t *testing.T, status int, body string) {
	t.Helper()
	directEnv(t)
	t.Setenv("OPENROUTER_API_KEY", "fixture")
	old := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = old })
	http.DefaultTransport = directTransport(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
}

func TestDirectAskJSONFailure(t *testing.T) {
	for _, c := range []struct {
		status     int
		body, text string
	}{
		{402, `{"error":{"message":"no credit"}}`, ""},
		{200, "data: {\"choices\":[{\"delta\":{\"content\":\"half\"}}]}\n", "half"},
	} {
		openRouter(t, c.status, c.body)
		var out, stderr bytes.Buffer
		code := Main([]string{"ask", "--direct", "--json", "question"}, nil, &out, &stderr)
		var got askResult
		if err := json.Unmarshal(out.Bytes(), &got); err != nil {
			t.Fatalf("status %d: stdout %q: %v", c.status, out.String(), err)
		}
		if code != exitError || got.Error == "" || got.Text != c.text || got.Aborted || !strings.Contains(stderr.String(), got.Error) {
			t.Fatalf("exit %d, %+v, stderr %q", code, got, stderr.String())
		}
	}
	// Nor does a failure before the request leave the script without an object.
	var early bytes.Buffer
	if code := Main([]string{"ask", "--direct", "--json", "-b", "nobody", "question"}, nil, &early, io.Discard); code == 0 || !strings.Contains(early.String(), `"error":"`) {
		t.Fatalf("unknown bot: exit %d, stdout %q", code, early.String())
	}
	// Without --json a failure prints nothing on stdout.
	openRouter(t, 402, "")
	var out bytes.Buffer
	if code := Main([]string{"ask", "--direct", "question"}, nil, &out, io.Discard); code != exitError || out.Len() != 0 {
		t.Fatalf("exit %d, stdout %q", code, out.String())
	}
}

func TestDirectAskJSONTimeout(t *testing.T) {
	openRouter(t, 200, "")
	http.DefaultTransport = directTransport(func(r *http.Request) (*http.Response, error) {
		<-r.Context().Done()
		return nil, r.Context().Err()
	})
	var out bytes.Buffer
	code := Main([]string{"ask", "--direct", "--json", "--timeout", (20 * time.Millisecond).String(), "question"}, nil, &out, io.Discard)
	var got askResult
	if json.Unmarshal(out.Bytes(), &got) != nil || code != exitTimeout || !got.Aborted || got.Error == "" {
		t.Fatalf("exit %d, stdout %q", code, out.String())
	}
}
