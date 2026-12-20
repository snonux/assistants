package chats

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"git.buetow.org/assistants/internal/bots"
	"git.buetow.org/assistants/internal/pirpc"
	"git.buetow.org/assistants/internal/sessions"
)

// tempEnv is a manager with a scratch in a directory, and a record of
// what was begun and removed there.
type tempEnv struct {
	m       *Manager
	sp      *fakeSpawner
	bot     *bots.Bot
	home    string
	scratch string
	mu      sync.Mutex
	begun   []string
	removed []string
}

func (e *tempEnv) wasRemoved(chatID string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, id := range e.removed {
		if id == chatID {
			return true
		}
	}
	return false
}

func setupTemp(t *testing.T) *tempEnv {
	t.Helper()
	e := &tempEnv{scratch: t.TempDir()}
	e.m, e.sp, e.bot, e.home = setupIn(t)
	root, err := os.OpenRoot(e.scratch)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Close() })
	e.m.Temp = &Temp{
		Sessions: sessions.NewScratchStore(root),
		Attach: func(chatID string) Attach {
			return func(text string, _ []string, _ bool) (string, []pirpc.Image, error) { return text, nil, nil }
		},
		Begin: func(id string) { e.mu.Lock(); e.begun = append(e.begun, id); e.mu.Unlock() },
		Remove: func(id string) error {
			e.mu.Lock()
			e.removed = append(e.removed, id)
			e.mu.Unlock()
			return os.RemoveAll(filepath.Join(e.scratch, id))
		},
		TTL: time.Hour, Max: 2,
	}
	return e
}

// sessionFile writes what pi would have by a chat's first answer.
func (e *tempEnv) sessionFile(t *testing.T, chatID string) {
	t.Helper()
	dir := filepath.Join(e.scratch, chatID, "session")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	lines := []string{
		`{"type":"session","version":3,"id":"` + chatID + `","timestamp":"2026-12-18T10:00:00.000Z"}`,
		`{"type":"model_change","id":"c1","parentId":null,"timestamp":"2026-12-18T10:00:00.500Z","provider":"ollama-cloud","modelId":"qwen4:35b-cloud"}`,
		`{"type":"message","id":"m1","parentId":"c1","timestamp":"2026-12-18T10:00:01.000Z","message":{"role":"user","content":[{"type":"text","text":"The question"}]}}`,
		`{"type":"message","id":"m2","parentId":"m1","timestamp":"2026-12-18T10:00:02.000Z","message":{"role":"assistant","content":[{"type":"text","text":"The answer"}]}}`,
	}
	if err := os.WriteFile(filepath.Join(dir, "2026-12-18T10-00-00-000Z_"+chatID+".jsonl"), []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func (e *tempEnv) artifact(t *testing.T, chatID string) string {
	t.Helper()
	dir := filepath.Join(e.scratch, chatID, "workspace")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "note.txt")
	if err := os.WriteFile(file, []byte("only in scratch"), 0o644); err != nil {
		t.Fatal(err)
	}
	return file
}

// talk sends one prompt and waits for the run to settle.
func talk(t *testing.T, c *Chat, text string) {
	t.Helper()
	sub, _ := c.Subscribe(0, "")
	defer sub.Unsubscribe()
	if _, err := c.Prompt(context.Background(), text, nil, false); err != nil {
		t.Fatal(err)
	}
	next(t, sub, "agent_settled")
}

// A temporary chat is in no list and on no kept volume, and its pi is
// started on the scratch; it outlives its process, which starts again
// from the chat's file like any chat's.
func TestTemporaryChatLivesOnlyInTheManager(t *testing.T) {
	e := setupTemp(t)
	e.m.Acks = OpenAckLog(filepath.Join(t.TempDir(), "acks.json"))
	c, err := e.m.CreateTemp(e.bot.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !c.Temp || len(e.begun) != 1 || e.begun[0] != c.ID {
		t.Fatalf("created: temp %v, begun %v", c.Temp, e.begun)
	}
	sub, _ := c.Subscribe(0, "")
	defer sub.Unsubscribe()
	if _, err := c.Once("id-1", func() (string, error) { return c.Prompt(context.Background(), "hi", nil, false) }); err != nil {
		t.Fatal(err)
	}
	next(t, sub, "agent_settled")
	// The end moved with the answer, and the clients were told.
	next(t, sub, "expires")
	if left := time.Until(c.Expires()); left < 59*time.Minute || left > time.Hour {
		t.Errorf("expires in %s", left)
	}
	if sp := e.sp.spawns[0]; !sp.Temp || sp.SessionID != c.ID || sp.SessionFile != "" {
		t.Errorf("spawn: %+v", sp)
	}
	if pending := e.m.Pending(e.bot.ID, nil); len(pending) != 0 {
		t.Errorf("a temporary chat is listed: %+v", pending)
	}
	// Not titled after its first message: the name is shown in the list
	// of the open temporary chats, which must not carry what was said.
	if temps := e.m.Temps(); len(temps) != 1 || temps[0].ID != c.ID || temps[0].Name != TempName || temps[0].Running {
		t.Errorf("Temps: %+v", temps)
	}
	if _, ok := e.m.Acks.seenBefore(c.ID, "id-1"); ok {
		t.Error("the prompt id of a temporary chat was written to the ack log")
	}
	if _, err := os.Stat(filepath.Join(e.home, "bots", e.bot.ID, "sessions")); err == nil {
		t.Error("the bot got a sessions directory")
	}
	if e.m.Temporary(e.bot.ID, c.ID) != c || e.m.Temporary("99999999-9999-4999-8999-999999999999", c.ID) != nil {
		t.Error("Temporary does not find the chat by its bot")
	}
	// Idle: the process goes, the chat stays, and comes back on its file
	// with the model it was using.
	e.sessionFile(t, c.ID)
	sub.Unsubscribe()
	e.m.IdleAfter = 0
	time.Sleep(5 * time.Millisecond)
	e.m.Sweep()
	if e.m.Temporary(e.bot.ID, c.ID) == nil {
		t.Fatal("the sweep forgot a temporary chat")
	}
	talk(t, c, "again")
	if sp := e.sp.spawns[1]; !sp.Temp || sp.SessionID != c.ID || !strings.HasSuffix(sp.SessionFile, "_"+c.ID+".jsonl") || sp.Model != "ollama-cloud/qwen4:35b-cloud" {
		t.Errorf("second spawn: %+v", sp)
	}
	if sess, err := e.m.ReadTemp(c); err != nil || len(sess.Entries) != 2 {
		t.Errorf("history: %v %+v", err, sess)
	}
}

// Only so many at once, and none while the server says why not.
func TestTemporaryLimitAndOff(t *testing.T) {
	e := setupTemp(t)
	a, _ := e.m.CreateTemp(e.bot.ID)
	if _, err := e.m.CreateTemp(e.bot.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.m.CreateTemp(e.bot.ID); !errors.Is(err, ErrTempLimit) {
		t.Fatalf("a third of two: %v", err)
	}
	// Ordinary chats do not count, and are not counted.
	if _, err := e.m.Create(e.bot.ID); err != nil {
		t.Fatal(err)
	}
	e.m.Close(a.ID)
	if _, err := e.m.CreateTemp(e.bot.ID); err != nil {
		t.Fatalf("after one was closed: %v", err)
	}
	e.m.Close(a.ID) // again: nothing happens
	off := ""
	e.m.Temp.Off = func() string { return off }
	off = "Not now."
	var why *TempOffError
	if _, err := e.m.CreateTemp(e.bot.ID); !errors.As(err, &why) || why.Reason != "Not now." || e.m.TempOff() != "Not now." {
		t.Fatalf("while off: %v", err)
	}
	e.m.Temp = nil
	if _, err := e.m.CreateTemp(e.bot.ID); !errors.As(err, &why) {
		t.Fatalf("without a scratch: %v", err)
	}
	if _, err := e.m.CreateTemp("99999999-9999-4999-8999-999999999999"); !errors.Is(err, bots.ErrNotFound) {
		t.Fatalf("for an unknown bot: %v", err)
	}
}

// Nothing said for the TTL ends the chat: its clients are told why, its
// scratch is removed after pi has gone, and it is not found again. A
// chat that is answering is left alone, and looking at a chat does not
// keep it.
func TestTemporaryChatExpires(t *testing.T) {
	e := setupTemp(t)
	e.m.Temp.TTL = 40 * time.Millisecond
	quiet, _ := e.m.CreateTemp(e.bot.ID)
	talk(t, quiet, "hi")
	artifact := e.artifact(t, quiet.ID)
	busy, _ := e.m.CreateTemp(e.bot.ID)
	if _, err := busy.Prompt(context.Background(), "hold", nil, false); err != nil {
		t.Fatal(err)
	}
	sub, _ := quiet.Subscribe(0, "")
	time.Sleep(60 * time.Millisecond)
	if _, err := e.m.Open(e.bot.ID, quiet.ID); err != nil { // a client looks: no activity
		t.Fatal(err)
	}
	e.m.SweepTemp()
	for range sub.C { // drained until the server closes it
	}
	if sub.Reason != "expired" || !strings.Contains(sub.Message, "This temporary chat has ended") || !strings.Contains(sub.Message, "nothing was said in it for") {
		t.Errorf("closed with %q %q", sub.Reason, sub.Message)
	}
	if !e.wasRemoved(quiet.ID) || e.wasRemoved(busy.ID) {
		t.Errorf("removed: %v", e.removed)
	}
	if _, err := os.Stat(artifact); !os.IsNotExist(err) {
		t.Errorf("workspace artifact after expiry: %v", err)
	}
	select {
	case <-e.sp.procs[0].exited:
	default:
		t.Error("the scratch was removed before pi had gone")
	}
	if _, err := e.m.Open(e.bot.ID, quiet.ID); !errors.Is(err, ErrTempEnded) || !errors.Is(err, sessions.ErrNotFound) {
		t.Errorf("open after the end: %v", err)
	}
	if !e.m.Ended(quiet.ID) || e.m.Temporary(e.bot.ID, quiet.ID) != nil {
		t.Error("the chat is still known as live")
	}
	if _, err := quiet.Prompt(context.Background(), "late", nil, false); !errors.Is(err, ErrTempEnded) {
		t.Errorf("a prompt after the end: %v", err)
	}
	if e.m.Temporary(e.bot.ID, busy.ID) == nil {
		t.Error("a chat that is answering was ended")
	}
}

// Closing ends it at once, with the sentence for whoever watches; the
// bot's deletion closes its temporary chats too.
func TestTemporaryChatIsClosed(t *testing.T) {
	e := setupTemp(t)
	c, _ := e.m.CreateTemp(e.bot.ID)
	talk(t, c, "hi")
	sub, _ := c.Subscribe(0, "")
	e.m.Close(c.ID)
	for range sub.C {
	}
	if sub.Reason != "deleted" || sub.Message != "This temporary chat has ended." {
		t.Errorf("closed with %q %q", sub.Reason, sub.Message)
	}
	if !e.wasRemoved(c.ID) {
		t.Error("the scratch stayed")
	}
	other, _ := e.m.CreateTemp(e.bot.ID)
	e.m.CloseBot(e.bot.ID)
	if !e.wasRemoved(other.ID) || e.m.Temporary(e.bot.ID, other.ID) != nil {
		t.Error("the bot's temporary chat outlived the bot")
	}
	// An ordinary chat's end carries no sentence, as before.
	plain, _ := e.m.Create(e.bot.ID)
	psub, _ := plain.Subscribe(0, "")
	e.m.Close(plain.ID)
	for range psub.C {
	}
	if psub.Reason != "deleted" || psub.Message != "" || e.wasRemoved(plain.ID) || e.m.Ended(plain.ID) {
		t.Errorf("an ordinary chat: %q %q", psub.Reason, psub.Message)
	}
}

// A chat that had an answer and whose file is gone (the agent container
// started anew and emptied the scratch) is over: it must not go on as
// an empty chat that looks like the old one.
func TestTemporaryChatWithoutItsFileEnds(t *testing.T) {
	e := setupTemp(t)
	remove := e.m.Temp.Remove
	removed := make(chan struct{}, 1)
	e.m.Temp.Remove = func(id string) error {
		err := remove(id)
		select {
		case removed <- struct{}{}:
		default:
		}
		return err
	}
	c, _ := e.m.CreateTemp(e.bot.ID)
	talk(t, c, "hi") // the fake pi answers and writes no file
	artifact := e.artifact(t, c.ID)
	e.m.IdleAfter = 0
	time.Sleep(5 * time.Millisecond)
	e.m.Sweep()
	sub, _ := c.Subscribe(0, "")
	if _, err := c.Prompt(context.Background(), "again", nil, false); !errors.Is(err, ErrTempEnded) {
		t.Fatalf("a prompt on the lost chat: %v", err)
	}
	for range sub.C {
	}
	if sub.Reason != "lost" || !strings.Contains(sub.Message, "scratch space was lost") {
		t.Errorf("closed with %q %q", sub.Reason, sub.Message)
	}
	select {
	case <-removed:
	case <-time.After(time.Second):
		t.Fatal("the lost chat's workspace was not removed")
	}
	if _, err := os.Stat(artifact); !os.IsNotExist(err) {
		t.Errorf("workspace artifact after loss: %v", err)
	}
	if len(e.sp.spawns) != 1 {
		t.Errorf("%d processes were started", len(e.sp.spawns))
	}
}

// A branch would be a kept copy.
func TestTemporaryChatIsNotBranched(t *testing.T) {
	e := setupTemp(t)
	c, _ := e.m.CreateTemp(e.bot.ID)
	e.sessionFile(t, c.ID)
	if _, err := e.m.Fork(context.Background(), e.bot.ID, c.ID, "m1"); !errors.Is(err, ErrTemporary) {
		t.Fatalf("fork: %v", err)
	}
	if len(e.sp.spawns) != 0 {
		t.Error("a helper process was started")
	}
}

func TestSpan(t *testing.T) {
	for d, want := range map[time.Duration]string{time.Hour: "60 minutes", time.Minute: "1 minute", 30 * time.Second: "30 seconds", time.Second: "1 second", 90 * time.Second: "2 minutes"} {
		if got := span(d); got != want {
			t.Errorf("span(%s) = %q, want %q", d, got, want)
		}
	}
}

// EndTemps ends the temporary chats and nothing else, and a temporary
// chat whose bot is gone is ended by the list instead of shown in it.
func TestEndTempsAndTheChatsOfADeletedBot(t *testing.T) {
	e := setupTemp(t)
	plain, err := e.m.Create(e.bot.ID)
	if err != nil {
		t.Fatal(err)
	}
	a, _ := e.m.CreateTemp(e.bot.ID)
	b, _ := e.m.CreateTemp(e.bot.ID)
	if n := e.m.EndTemps(); n != 2 || !e.m.Ended(a.ID) || !e.m.Ended(b.ID) || len(e.m.Temps()) != 0 {
		t.Errorf("EndTemps: %d, left %+v", n, e.m.Temps())
	}
	if _, err := e.m.Open(e.bot.ID, plain.ID); err != nil {
		t.Errorf("EndTemps ended an ordinary chat: %v", err)
	}
	orphan, _ := e.m.CreateTemp(e.bot.ID)
	if err := e.m.bots.Delete(e.bot.ID); err != nil {
		t.Fatal(err)
	}
	if temps := e.m.Temps(); len(temps) != 0 {
		t.Errorf("the chat of a deleted bot is listed: %+v", temps)
	}
	for i := 0; i < 100 && !e.m.Ended(orphan.ID); i++ {
		time.Sleep(5 * time.Millisecond)
	}
	if !e.m.Ended(orphan.ID) {
		t.Error("the chat of a deleted bot was not ended")
	}
}
