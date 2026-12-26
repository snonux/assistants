package api

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"git.buetow.org/assistants/internal/bots"
	"git.buetow.org/assistants/internal/replica"
)

func fullPair(t *testing.T) (a, b *env, pair *replica.Sync) {
	a, b = fullEnv(t), fullEnv(t)
	b.server.Passive = true
	return a, b, &replica.Sync{Local: testReplica(t, a), Remote: testReplica(t, b)}
}

// The bots own their directories. Whatever one does there, the rest of
// the installation goes on replicating.
func TestBotCannotStopReplication(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads everything")
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	for name, c := range map[string]struct {
		do       func(dir string)
		deferred int
	}{
		"private file":             {func(d string) { must(os.WriteFile(d+"/key", []byte("k"), 0)) }, 1},
		"private directory":        {func(d string) { must(os.Mkdir(d+"/private", 0)) }, 1},
		"private memory":           {func(d string) { must(os.Chmod(d+"/memory", 0)) }, 3}, // the directory (as memory and as workspace) and the note
		"file becomes directory":   {func(d string) { must(os.Remove(d + "/one")); must(os.Mkdir(d+"/one", 0o755)) }, 0},
		"directory becomes a file": {func(d string) { must(os.RemoveAll(d + "/sub")); must(os.WriteFile(d+"/sub", nil, 0o600)) }, 1},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			a, b, pair := fullPair(t)
			bot, err := a.server.Bots.Create(bots.Bot{Name: "x"})
			must(err)
			home := "bots/" + bot.ID + "/"
			for _, f := range []string{"one", "sub/two", "memory/note.md"} {
				must(a.server.Home.Write(home+f, []byte("text")))
			}
			syncNow(t, pair)
			dir := filepath.Join(a.home, home)
			c.do(dir)
			t.Cleanup(func() { _ = os.Chmod(dir+"/memory", 0o755); _ = os.Chmod(dir+"/private", 0o755) })
			must(a.server.Home.Write(home+"later", []byte("text")))
			if err := pair.Run(t.Context()); err != nil {
				t.Fatal("the pass ended:", err)
			}
			for _, f := range []string{"later", "one", "sub/two", "memory/note.md"} {
				if b.server.readHome(home+f) != "text" {
					t.Error("missing on the peer:", f)
				}
			}
			if st, _ := pair.Status(); st.Deferred != c.deferred {
				t.Error("deferred:", st.Deferred)
			}
		})
	}
}

func TestInterruptedRoomReplicates(t *testing.T) {
	a, b, pair := fullPair(t)
	room := `{"messages":[{"id":"x","name":"You","text":"hi","at":"2026-12-01T00:00:00Z"}],"running":true}`
	if err := os.WriteFile(filepath.Join(a.config, "room.json"), []byte(room), 0o600); err != nil {
		t.Fatal(err)
	}
	syncNow(t, pair)
	want, _ := a.server.GroupChat.State()
	got, err := b.server.GroupChat.State()
	if err != nil || len(got.Messages) != 1 || got.Running || got.Error != want.Error {
		t.Fatal(got, err)
	}
	if st := syncNow(t, pair); st.Sent+st.Received != 0 {
		t.Fatal("the room does not settle", st)
	}
}

func TestPlaceholderSurvivesProfileUpdate(t *testing.T) {
	src, dst := newEnv(t), fullEnv(t)
	bot, err := src.server.Bots.Create(bots.Bot{Name: "x", Web: true})
	if err != nil {
		t.Fatal(err)
	}
	first, err := src.server.Bots.Portable(bot.ID)
	if err != nil {
		t.Fatal(err)
	}
	d, key := ReplicaFiles{dst.server}, "profile/"+bot.ID
	if err = d.Replace(key, "", first); err != nil {
		t.Fatal(err)
	}
	// The pass ended here, before the permissions, and the name changed.
	next := []byte(strings.Replace(string(first), `"Name":"x"`, `"Name":"y"`, 1))
	if err = d.Replace(key, replica.Hash(first), next); err != nil {
		t.Fatal(err)
	}
	if got, err := d.Read("access/" + bot.ID); got != nil || err != nil {
		t.Fatal("the placeholder counts as a decision:", string(got), err)
	}
}

func TestDeletingKeepsResultsOfRepeatedCallIDs(t *testing.T) {
	line := func(id, parent, msg string) string {
		return `{"type":"message","id":"` + id + `","parentId":"` + parent + `","timestamp":"2026-12-01T00:00:00Z","message":` + msg + "}\n"
	}
	const call = `{"role":"assistant","content":[{"type":"toolCall","id":"call_0","name":"bash"}]}`
	const result = `{"role":"toolResult","toolCallId":"call_0","content":[]}`
	data := line("1", "", call) + line("2", "1", result) + line("3", "2", call) + line("4", "3", result)
	for deleted, want := range map[string]string{"1": "custom custom message message", "3": "message message custom custom"} {
		out, err := removeMessages([]byte(data), []string{deleted})
		if err != nil {
			t.Fatal(err)
		}
		var types []string
		for row := range strings.Lines(string(out)) {
			var e struct{ Type string }
			if err := json.Unmarshal([]byte(row), &e); err != nil {
				t.Fatal(err)
			}
			types = append(types, e.Type)
		}
		if got := strings.Join(types, " "); got != want {
			t.Errorf("deleting %s: %s", deleted, got)
		}
	}
}
