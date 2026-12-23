package cli

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"git.buetow.org/assistants/internal/workspace"
)

func TestDirectCutAnswerIsKept(t *testing.T) {
	openRouter(t, 200, "data: {\"choices\":[{\"delta\":{\"content\":\"half\"},\"finish_reason\":\"length\"}]}\n\ndata: [DONE]\n")
	s := &directSession{}
	err := s.answer("question", 0, newAnswerWriter(io.Discard, nil))
	if err == nil || !strings.Contains(err.Error(), "length limit") || len(s.turns) != 1 || s.turns[0].Answer != "half" {
		t.Fatalf("%v, turns %+v", err, s.turns)
	}
	var out strings.Builder
	if code := Main([]string{"ask", "--direct", "question"}, nil, &out, io.Discard); code != exitError || out.String() != "half\n" {
		t.Fatalf("exit %d, %q", code, out.String())
	}
}

func TestDirectFailureNamesChangedFiles(t *testing.T) {
	openRouter(t, 200, "")
	t.Setenv("HOME", t.TempDir())
	files, err := workspace.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer files.Close()
	reply := `data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"a","function":{"name":"local_write","arguments":"{\"path\":\"new.txt\",\"content\":\"x\"}"}}]},"finish_reason":"tool_calls"}]}` + "\n\ndata: [DONE]\n"
	calls := 0
	http.DefaultTransport = directTransport(func(*http.Request) (*http.Response, error) {
		calls++
		if calls == 1 {
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(reply))}, nil
		}
		return &http.Response{StatusCode: 502, Body: http.NoBody}, nil
	})
	s := &directSession{files: files}
	err = s.answer("question", 0, newAnswerWriter(io.Discard, nil))
	if err == nil || !strings.Contains(err.Error(), "already changed: new.txt") || len(s.turns) != 0 {
		t.Fatalf("%v, turns %+v", err, s.turns)
	}
}
