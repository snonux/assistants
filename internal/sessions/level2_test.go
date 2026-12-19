package sessions

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The time of the newest answer is what read marks are compared with.
func TestLastAnswer(t *testing.T) {
	s, _ := home(t)
	infos, _ := s.List(bot)
	sess, err := s.Read(bot, chat)
	if err != nil || len(infos) != 1 {
		t.Fatal(err)
	}
	var newest string
	for _, e := range sess.Entries {
		if Role(e.Message) == "assistant" {
			newest = e.Timestamp
		}
	}
	want, err := time.Parse(time.RFC3339Nano, newest)
	if err != nil {
		t.Fatal(err)
	}
	if infos[0].LastAnswer == nil || !infos[0].LastAnswer.Equal(want) {
		t.Errorf("last answer: %v, want %v", infos[0].LastAnswer, want)
	}
	if infos[0].ForkedFrom != "" {
		t.Errorf("a chat that is no branch says it is one of %q", infos[0].ForkedFrom)
	}
}

// A branch names its origin in the header; only an id is taken from
// that path, which the agent container wrote.
func TestForkedFrom(t *testing.T) {
	const origin = "aaaaaaaa-1111-4111-8111-111111111111"
	for parent, want := range map[string]string{
		"/home/agent/bots/b/sessions/2026-12-18T10-00-00-000Z_" + origin + ".jsonl": origin,
		"2026-12-18T10-00-00-000Z_" + origin + ".jsonl":                             origin,
		"/home/agent/bots/b/sessions/notes.jsonl":                                   "",
		"/home/agent/bots/b/sessions/x_../../../etc/passwd":                         "",
		"x_<script>.jsonl": "",
		"":                 "",
	} {
		if got := parentID(parent); got != want {
			t.Errorf("%q: %q, want %q", parent, got, want)
		}
	}
	dir := t.TempDir()
	sdir := filepath.Join(dir, Dir(bot))
	_ = os.MkdirAll(sdir, 0o755)
	const branch = "bbbbbbbb-2222-4222-8222-222222222222"
	header := `{"type":"session","id":"` + branch + `","timestamp":"2026-12-19T10:00:00.000Z","parentSession":"/h/2026_` + origin + `.jsonl"}` + "\n"
	_ = os.WriteFile(filepath.Join(sdir, "2026_"+branch+".jsonl"), []byte(header), 0o644)
	root, _ := os.OpenRoot(dir)
	defer root.Close()
	sess, err := NewStore(root).Read(bot, branch)
	if err != nil || sess.ForkedFrom != origin || sess.LastAnswer != nil {
		t.Errorf("the branch: %+v %v", sess, err)
	}
}

// A tool's details are its own: Lean takes the bytes of image blocks
// out and nothing else, so details.images (the pictures a tool left in
// the home, by path) reach the clients as written, in the history and
// in events.
func TestLeanKeepsToolDetails(t *testing.T) {
	details := `"details":{"images":[{"path":"bots/b/chart.png","name":"chart.png"}],"n":1}`
	for _, rec := range []string{
		`{"role":"toolResult","toolName":"bash","content":[{"type":"text","text":"done"},{"type":"image","data":"AAAA","mimeType":"image/png"}],` + details + `}`,
		`{"type":"tool_execution_end","toolName":"bash","result":{"content":[{"type":"image","data":"AAAA","mimeType":"image/png"}],` + details + `}}`,
	} {
		out := string(Lean([]byte(rec)))
		if !strings.Contains(out, `"images":[{"name":"chart.png","path":"bots/b/chart.png"}]`) || !strings.Contains(out, `"n":1`) {
			t.Errorf("the details changed: %s", out)
		}
		if strings.Contains(out, "AAAA") || !strings.Contains(out, `"omitted":true`) {
			t.Errorf("the image block kept its data: %s", out)
		}
	}
}
