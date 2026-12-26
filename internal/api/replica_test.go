package api

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"git.buetow.org/assistants/internal/bots"
	"git.buetow.org/assistants/internal/journal"
	"git.buetow.org/assistants/internal/replica"
	"git.buetow.org/assistants/internal/sessions"
)

func testReplica(t *testing.T, e *env) *replica.Node {
	j, err := journal.Open(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { j.Close() })
	e.server.Journal = j
	e.server.Chats.Journal = j
	e.server.Ready = func() bool { return true }
	n, err := replica.New(j, ReplicaFiles{e.server})
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func syncNow(t *testing.T, s *replica.Sync) replica.Status {
	t.Helper()
	if err := s.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	st, err := s.Status()
	if err != nil || st.Deferred > 0 {
		t.Fatal(st, err)
	}
	return st
}

func TestInfoWithUnavailableJournal(t *testing.T) {
	e := newEnv(t)
	testReplica(t, e)
	e.server.Passive = true
	var healthy map[string]any
	if code := e.do("GET", "/api/info", nil, &healthy); code != 200 || healthy["sync_conflicts"] != float64(0) {
		t.Fatalf("healthy journal: status %d, info %v", code, healthy)
	}
	if err := e.server.Journal.DB.Close(); err != nil {
		t.Fatal(err)
	}
	var info map[string]any
	if code := e.do("GET", "/api/info", nil, &info); code != 200 {
		t.Fatalf("unavailable journal: status %d, want 200", code)
	}
	if _, ok := info["sync_conflicts"]; ok || info["sync_peer"] != true || info["ready"] != true {
		t.Fatalf("want ready peer without sync_conflicts, got %v", info)
	}
}

func TestReplicaRoundTrip(t *testing.T) {
	a, b := newEnv(t), newEnv(t)
	s := &replica.Sync{Local: testReplica(t, a), Remote: testReplica(t, b)}
	a.server.Sync = s
	bot, err := a.server.Bots.Create(bots.Bot{Name: "first", Web: true, Browsing: bots.Browsing{Browser: true}})
	if err != nil {
		t.Fatal(err)
	}
	file := "bots/" + bot.ID + "/memory/test.md"
	if err = a.server.Home.Write(file, []byte("memory")); err != nil {
		t.Fatal(err)
	}
	upload, err := a.server.Uploads.Save("hello.txt", []byte("content"))
	if err != nil {
		t.Fatal(err)
	}
	var status replica.Status
	if a.do("POST", "/api/sync", nil, nil) != 200 || a.do("GET", "/api/sync", nil, &status) != 200 || status.Sent != 4 {
		t.Fatal(status)
	}
	profile, err := b.server.Bots.Get(bot.ID)
	if err != nil || profile.Web || profile.Browser || len(profile.DisabledTools) == 0 {
		t.Fatal("grants copied", err)
	}
	_, data, err := b.server.Uploads.Open(upload.ID)
	if err != nil || string(data) != "content" {
		t.Fatal(err)
	}
	if err = b.server.Home.Write(file, []byte("updated")); err != nil {
		t.Fatal(err)
	}
	syncNow(t, s)
	if a.server.readHome(file) != "updated" {
		t.Fatal("memory not returned")
	}
	if b.do("GET", "/replica/v1/list", nil, nil) == 200 {
		t.Fatal("public replica route")
	}
}

func TestDivergentSessions(t *testing.T) {
	a, b := newEnv(t), newEnv(t)
	s := &replica.Sync{Local: testReplica(t, a), Remote: testReplica(t, b)}
	bot, err := a.server.Bots.Create(bots.Bot{Name: "first"})
	if err != nil {
		t.Fatal(err)
	}
	id := bots.NewID()
	file := sessions.Dir(bot.ID) + "/time_" + id + ".jsonl"
	var rec records
	rec.add(id, "session", time.Now(), fields{"version": 3})
	rec.add("001", "message", time.Now(), fields{"message": fields{"role": "user", "content": "question"}})
	if err = a.server.Home.Write(file, rec.Bytes()); err != nil {
		t.Fatal(err)
	}
	syncNow(t, s)
	for i, e := range []*env{a, b} {
		f, err := e.server.Sessions.Find(bot.ID, id)
		if err != nil {
			t.Fatal(err)
		}
		var row records
		row.parent = "001"
		row.add("002", "message", time.Now(), fields{"message": fields{"role": "assistant", "content": []string{"one", "two"}[i]}})
		if err = e.server.Home.Write(f, append(bytes.Clone(rec.Bytes()), row.Bytes()...)); err != nil {
			t.Fatal(err)
		}
	}
	s.Review = func(context.Context, string, []byte, []byte, []byte) (string, error) { return "both", nil }
	st := syncNow(t, s)
	if len(st.Conflicts) != 1 {
		t.Fatal(st)
	}
	c := st.Conflicts[0]
	if err = s.Resolve(t.Context(), replica.Resolution{ID: c.ID, Choose: "edit", Text: c.Proposal}); err != nil {
		t.Fatal(err)
	}
	syncNow(t, s)
	for _, e := range []*env{a, b} {
		list, err := e.server.Sessions.List(bot.ID)
		if err != nil || len(list) != 2 {
			t.Fatal(list, err)
		}
		original, err := e.server.Sessions.Read(bot.ID, id)
		if err != nil || len(original.Entries) != 3 {
			t.Fatal(original, err)
		}
		data, _ := json.Marshal(original)
		if !strings.Contains(string(data), "Reviewed reconciliation") {
			t.Fatal("missing merge note")
		}
	}
}

func TestReplicaScope(t *testing.T) {
	e := newEnv(t)
	d := ReplicaFiles{e.server}
	for _, k := range []string{"profile/../../etc", "vault/password", "memory/" + bots.NewID() + "/../settings.json", "upload/" + bots.NewID() + "/..", "chat/" + bots.NewID() + "/../bad"} {
		if _, err := d.Read(k); err == nil {
			t.Error(k)
		}
	}
	bot, err := e.server.Bots.Create(bots.Bot{Name: "a"})
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(e.home, "bots", bot.ID, "memory", "bad.md")
	if err = os.Symlink("/etc/hosts", p); err != nil {
		t.Fatal(err)
	}
	if data, _ := d.Read("memory/" + bot.ID + "/memory/bad.md"); data != nil {
		t.Fatal("escaped home")
	}
}
