package api

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"git.buetow.org/assistants/internal/sessions"
)

// branchFile writes the session file of a branch as pi's fork does: the
// copied question has its old time, the branch's own one a later time.
// hour is when it was forked.
func (e *env) branchFile(botID, chatID, from string, hour int, own string) {
	e.t.Helper()
	at := func(min int) string { return fmt.Sprintf("2026-12-19T%02d:%02d:00.000Z", hour, min) }
	lines := []string{
		`{"type":"session","version":3,"id":"` + chatID + `","timestamp":"` + at(0) + `","cwd":"/x","parentSession":"/h/2026_` + from + `.jsonl"}`,
		`{"type":"message","id":"u1","parentId":null,"timestamp":"2026-12-18T10:00:01.000Z","message":{"role":"user","content":[{"type":"text","text":"Which boat?"}]}}`,
		`{"type":"message","id":"a1","parentId":"u1","timestamp":"2026-12-18T10:00:02.000Z","message":{"role":"assistant","content":[{"type":"text","text":"A ketch."}]}}`,
		`{"type":"message","id":"v2","parentId":"a1","timestamp":"` + at(1) + `","message":{"role":"user","content":[{"type":"text","text":"` + own + `"}]}}`,
	}
	file := filepath.Join(e.home, sessions.Dir(botID), "2026-12-19_"+chatID+".jsonl")
	if err := os.WriteFile(file, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		e.t.Fatal(err)
	}
}

// tree asks for a chat's tree and writes it as one line per chat.
func (e *env) tree(botID, chatID string) string {
	e.t.Helper()
	var got struct{ Chats []treeNode }
	if code := e.do("GET", "/api/bots/"+botID+"/chats/"+chatID+"/tree", nil, &got); code != 200 {
		e.t.Fatalf("tree: %d", code)
	}
	var b strings.Builder
	for _, n := range got.Chats {
		line := fmt.Sprintf("%s%s %d:%s", strings.Repeat("-", n.Depth), n.ID[:1], n.At, n.Question)
		if n.Gone {
			line = strings.Repeat("-", n.Depth) + n.ID[:1] + " gone"
		}
		b.WriteString(line + "\n")
	}
	return b.String()
}

func TestTreeOfBranches(t *testing.T) {
	const chatC, chatD = "cccccccc-3333-4333-8333-333333333333", "dddddddd-4444-4444-8444-444444444444"
	e := newEnv(t)
	b := e.bot("Ada")
	e.chatFile(b.ID, chatA, "Boats", "And a sloop?", time.Now())
	if got := e.tree(b.ID, chatA); got != "a 1:Which boat?\n" {
		t.Errorf("a chat without branches:\n%s", got)
	}
	e.branchFile(b.ID, chatB, chatA, 10, "And a yawl?")
	e.branchFile(b.ID, chatC, chatA, 9, "And a dinghy?") // made earlier: listed first
	e.branchFile(b.ID, chatD, chatB, 11, "How long is it?")
	want := "a 1:Which boat?\n-c 2:And a dinghy?\n-b 2:And a yawl?\n--d 2:How long is it?\n"
	for _, from := range []string{chatA, chatB, chatD} { // the same tree from wherever it is opened
		if got := e.tree(b.ID, from); got != want {
			t.Errorf("from %s:\n%s", from[:1], got)
		}
	}
	// A deleted chat stays as the place its branches hang on.
	if code := e.do("DELETE", "/api/bots/"+b.ID+"/chats/"+chatA, nil, nil); code != 200 {
		t.Fatal(code)
	}
	if got := e.tree(b.ID, chatD); got != "a gone\n-c 2:And a dinghy?\n-b 2:And a yawl?\n--d 2:How long is it?\n" {
		t.Errorf("after the first chat was deleted:\n%s", got)
	}
	// The files are written on the agent's side: a circle must not hang.
	e.branchFile(b.ID, chatB, chatD, 10, "And a yawl?")
	if got := e.tree(b.ID, chatD); strings.Count(got, "\n") != 2 {
		t.Errorf("a circle:\n%s", got)
	}
}

// A branch at a chat's first message copies nothing, so its file does
// not name the origin: the server remembers it, over a delete too.
func TestFirstMessageBranchKeepsItsOrigin(t *testing.T) {
	e := newEnv(t)
	b := e.bot("Ada")
	e.chatFile(b.ID, chatA, "Boats", "And a sloop?", time.Now())
	var made struct{ Chat sessions.Info }
	if code := e.do("POST", "/api/bots/"+b.ID+"/chats/"+chatA+"/fork", map[string]any{"entry": "u1"}, &made); code != 201 {
		t.Fatal(code)
	}
	if made.Chat.ForkedFrom != chatA {
		t.Errorf("the branch says it is from %q", made.Chat.ForkedFrom)
	}
	if got := e.tree(b.ID, made.Chat.ID); !strings.HasPrefix(got, "a 1:Which boat?\n-") {
		t.Errorf("the tree:\n%s", got)
	}
	if fail := e.do("GET", "/api/bots/"+b.ID+"/chats/"+chatB+"x/tree", nil, nil); fail != 404 {
		t.Errorf("an unknown chat: %d", fail)
	}
}
