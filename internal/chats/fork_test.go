package chats

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/snonux/assistants/internal/sessions"
)

const origin = "aaaaaaaa-1111-4111-8111-111111111111"

// The origin: two questions, the second with a photo attached, on a
// model other than the bot's own.
const originSession = `{"type":"session","version":3,"id":"` + origin + `","timestamp":"2026-12-18T10:00:00.000Z","cwd":"/home/agent/bots/b"}
{"type":"model_change","id":"m1","parentId":null,"timestamp":"2026-12-18T10:00:00.100Z","provider":"openrouter","modelId":"qwen/qwen4-35b-a3b"}
{"type":"thinking_level_change","id":"t1","parentId":"m1","timestamp":"2026-12-18T10:00:00.100Z","thinkingLevel":"high"}
{"type":"message","id":"u1","parentId":"t1","timestamp":"2026-12-18T10:00:01.000Z","message":{"role":"user","content":[{"type":"text","text":"first question"}]}}
{"type":"session_info","id":"n1","parentId":"u1","timestamp":"2026-12-18T10:00:01.100Z","name":"Boats"}
{"type":"message","id":"a1","parentId":"n1","timestamp":"2026-12-18T10:00:02.000Z","message":{"role":"assistant","content":[{"type":"text","text":"first answer"}]}}
{"type":"message","id":"u2","parentId":"a1","timestamp":"2026-12-18T10:00:03.000Z","message":{"role":"user","content":[{"type":"text","text":"what is this?\n\n[Attached files:\n- /home/agent/uploads/0b1c2d3e-0000-4000-8000-000000000001/boat.png (image, attached inline)\n]"},{"type":"image","data":"AAAA","mimeType":"image/png"}]}}
{"type":"message","id":"a2","parentId":"u2","timestamp":"2026-12-18T10:00:04.000Z","message":{"role":"assistant","content":[{"type":"text","text":"a boat"}]}}
`

// forkSetup is setup with the origin's session file in place, and a
// fake pi that forks by writing a new session file, as pi does.
func forkSetup(t *testing.T) (*Manager, *fakeSpawner, string, string) {
	t.Helper()
	m, sp, bot, home := setupIn(t)
	sdir := filepath.Join(home, sessions.Dir(bot.ID))
	if err := os.MkdirAll(sdir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sdir, "2026-12-18T10-00-00-000Z_"+origin+".jsonl"), []byte(originSession), 0o644); err != nil {
		t.Fatal(err)
	}
	const branch = "bbbbbbbb-2222-4222-8222-222222222222"
	sp.fork = func(entryID string) string {
		header := `{"type":"session","version":3,"id":"` + branch + `","timestamp":"2026-12-19T10:00:00.000Z","cwd":"/x","parentSession":"/home/agent/bots/b/sessions/2026-12-18T10-00-00-000Z_` + origin + `.jsonl"}` + "\n"
		lines := strings.SplitAfter(originSession, "\n")
		_ = os.WriteFile(filepath.Join(sdir, "2026-12-19T10-00-00-000Z_"+branch+".jsonl"), []byte(header+strings.Join(lines[1:6], "")), 0o644)
		return branch
	}
	return m, sp, bot.ID, branch
}

func TestForkMakesABranchOnAHelperProcess(t *testing.T) {
	m, sp, botID, branch := forkSetup(t)
	// The origin has a live, idle process of its own.
	c, err := m.Open(botID, origin)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Query(context.Background(), "get_commands"); err != nil {
		t.Fatal(err)
	}
	br, err := m.Fork(context.Background(), botID, origin, "u2")
	if err != nil {
		t.Fatal(err)
	}
	if br.Text != "what is this?" || len(br.Attachments) != 1 || br.Attachments[0].Name != "boat.png" || br.Attachments[0].Kind != "image" {
		t.Errorf("the message to edit: %q %+v", br.Text, br.Attachments)
	}
	if br.Chat.ID != branch || br.Chat.ForkedFrom != origin || br.Chat.Messages != 2 {
		t.Errorf("the branch: %+v", br.Chat)
	}
	if len(sp.procs) != 2 {
		t.Fatalf("processes: %d, want the origin's and a helper", len(sp.procs))
	}
	helper, spawn := sp.procs[1], sp.spawns[1]
	<-helper.exited // closed again
	if got := strings.Join(helper.seen, " "); got != "fork get_state set_session_name" {
		t.Errorf("the helper got: %s", got)
	}
	// On the origin's file, with the session's own model and level: a
	// start that changes neither writes nothing into the origin.
	if !strings.HasSuffix(spawn.SessionFile, "_"+origin+".jsonl") || spawn.Model != "openrouter/qwen/qwen4-35b-a3b" || spawn.Thinking != "high" {
		t.Errorf("the helper's spawn: %+v", spawn)
	}
	// The origin's process was not used and still runs.
	select {
	case <-sp.procs[0].closed:
		t.Error("the fork stopped the origin's process")
	default:
	}
	if _, err := c.Query(context.Background(), "get_commands"); err != nil {
		t.Errorf("the origin's process after the fork: %v", err)
	}
}

func TestForkAtTheFirstMessageIsADraft(t *testing.T) {
	m, sp, botID, _ := forkSetup(t)
	br, err := m.Fork(context.Background(), botID, origin, "u1")
	if err != nil {
		t.Fatal(err)
	}
	if br.Text != "first question" || len(br.Attachments) != 0 || br.Chat.Name != "Boats (branch)" {
		t.Errorf("the branch: %+v", br)
	}
	if len(sp.procs) != 0 {
		t.Error("a process was started for a branch that has nothing to copy")
	}
	if len(m.Pending(botID, nil)) != 0 {
		t.Error("the draft is in the list before its first message")
	}
	// With its first message it runs on the origin's model and takes the
	// branch's name, not one made from the message.
	c, err := m.Open(botID, br.Chat.ID)
	if err != nil {
		t.Fatal(err)
	}
	sub, _ := c.Subscribe(0, "")
	if _, err := c.Prompt(context.Background(), "first question, edited", nil, false); err != nil {
		t.Fatal(err)
	}
	next(t, sub, "agent_settled")
	if sp.spawns[0].Model != "openrouter/qwen/qwen4-35b-a3b" || sp.spawns[0].SessionID != br.Chat.ID {
		t.Errorf("the draft's spawn: %+v", sp.spawns[0])
	}
	if pending := m.Pending(botID, nil); len(pending) != 1 || pending[0].Name != "Boats (branch)" {
		t.Errorf("the draft after its first message: %+v", pending)
	}
}

func TestForkRefusals(t *testing.T) {
	m, sp, botID, _ := forkSetup(t)
	ctx := context.Background()
	if _, err := m.Fork(ctx, botID, origin, "nope"); !errors.Is(err, sessions.ErrNotFound) {
		t.Errorf("an unknown entry: %v", err)
	}
	if _, err := m.Fork(ctx, botID, origin, "a1"); !ErrInvalid(err) {
		t.Errorf("an assistant message: %v", err)
	}
	if _, err := m.Fork(ctx, botID, "cccccccc-3333-4333-8333-333333333333", "u1"); !errors.Is(err, sessions.ErrNotFound) {
		t.Errorf("an unknown chat: %v", err)
	}
	// While the chat answers its file is being written: busy.
	c, _ := m.Open(botID, origin)
	sub, _ := c.Subscribe(0, "")
	if _, err := c.Prompt(ctx, "hold", nil, false); err != nil {
		t.Fatal(err)
	}
	next(t, sub, "agent_start")
	if _, err := m.Fork(ctx, botID, origin, "u2"); !ErrBusy(err) {
		t.Errorf("while answering: %v", err)
	}
	if len(sp.procs) != 1 {
		t.Error("a refused fork started a process")
	}
}

func TestBranchName(t *testing.T) {
	for name, want := range map[string]string{"Boats": "Boats (branch)", "Boats (branch)": "Boats (branch 2)",
		"Boats (branch 2)": "Boats (branch 3)", "Boats (branch 9)": "Boats (branch 10)", "(branch) of a river": "(branch) of a river (branch)"} {
		if got := branchName(&sessions.Session{Info: sessions.Info{Name: name}}); got != want {
			t.Errorf("%q: %q", name, got)
		}
	}
	if got := branchName(&sessions.Session{Info: sessions.Info{Preview: "/remember the boat"}}); got != "the boat (branch)" {
		t.Errorf("an unnamed chat: %q", got)
	}
}
