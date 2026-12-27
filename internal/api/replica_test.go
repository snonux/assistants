package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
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

type unavailablePeer struct {
	replica.Endpoint
	disconnect context.CancelFunc
}

func (p unavailablePeer) List(context.Context) (replica.Manifest, error) {
	if p.disconnect != nil {
		p.disconnect()
	}
	// The HTTP transport also returns ErrOffline when the caller cancels.
	return replica.Manifest{}, replica.ErrOffline
}

func TestSyncNowDisconnect(t *testing.T) {
	a, b := newEnv(t), newEnv(t)
	s := &replica.Sync{Local: testReplica(t, a), Remote: testReplica(t, b)}
	a.server.Sync = s
	healthy := syncNow(t, s)
	check := func(disconnect, wantOffline bool) {
		t.Helper()
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		peer := unavailablePeer{}
		if disconnect {
			peer.disconnect = cancel
		}
		s.Remote = peer
		req := httptest.NewRequestWithContext(ctx, "POST", "/api/sync", nil)
		req.Header.Set("X-Assistants-Token", testToken)
		w := httptest.NewRecorder()
		a.server.Handler().ServeHTTP(w, req)
		if w.Code != 409 || (ctx.Err() != nil) != disconnect {
			t.Fatalf("POST /api/sync: code %d, context %v", w.Code, ctx.Err())
		}
		var st replica.Status
		if a.do("GET", "/api/sync", nil, &st) != 200 || st.Running || st.Offline != wantOffline || !st.LastSync.Equal(healthy.LastSync) {
			t.Fatalf("disconnect=%v: got %+v, want offline=%v and unchanged last sync", disconnect, st, wantOffline)
		}
	}
	check(true, false)
	check(false, true)
	check(true, true)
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

func writeReplicaSession(t *testing.T, e *env, bot, id, prefix string) []byte {
	t.Helper()
	var rec records
	rec.add(id, "session", time.Now(), fields{"version": 3, "name": prefix})
	if err := e.server.Home.Write(sessions.Dir(bot)+"/"+prefix+"_"+id+".jsonl", rec.Bytes()); err != nil {
		t.Fatal(err)
	}
	return rec.Bytes()
}

func TestReplicaSessionInventory(t *testing.T) {
	e := newEnv(t)
	n := testReplica(t, e)
	a, b := e.bot("first"), e.bot("second")
	id := bots.NewID()
	later := writeReplicaSession(t, e, a.ID, id, "later")
	first := writeReplicaSession(t, e, a.ID, id, "first")
	other := writeReplicaSession(t, e, b.ID, id, "other")
	check := func(want []byte) {
		t.Helper()
		m, err := n.List(t.Context())
		if err != nil || len(m.Deferred) != 0 {
			t.Fatal(err, m.Deferred)
		}
		for bot, data := range map[string][]byte{a.ID: want, b.ID: other} {
			if got, ok := m.Items["chat/"+bot+"/"+id]; !ok || got.Hash != replica.Hash(data) {
				t.Fatalf("bot %s: got %v, want %s", bot, got, replica.Hash(data))
			}
		}
	}
	// Find selects the lexically first match, regardless of creation order.
	check(first)
	for _, step := range []struct {
		remove string
		want   []byte
	}{{"first", later}, {"later", nil}} {
		if err := os.Remove(filepath.Join(e.home, sessions.Dir(a.ID), step.remove+"_"+id+".jsonl")); err != nil {
			t.Fatal(err)
		}
		check(step.want)
	}
}

func TestReplicaSessionLookupDuringPass(t *testing.T) {
	e := newEnv(t)
	d := ReplicaFiles{e.server}
	bot := e.bot("test")
	id := bots.NewID()
	key := "chat/" + bot.ID + "/" + id
	before, err := d.Inventory()
	if err != nil {
		t.Fatal(err)
	}
	listed := writeReplicaSession(t, e, bot.ID, id, "listed")
	inv, err := d.Inventory()
	if err != nil {
		t.Fatal(err)
	}
	earlier := writeReplicaSession(t, e, bot.ID, id, "earlier")
	check := func(read func(string) ([]byte, error), want []byte) {
		t.Helper()
		got, err := read(key)
		if err != nil || !bytes.Equal(got, want) {
			t.Fatalf("got %s, %v, want %s", got, err, want)
		}
	}
	check(inv.Read, listed)     // the pass uses the name it listed
	check(d.Read, earlier)      // outside the pass, look up the name again
	check(before.Read, earlier) // missing from the list, but present now
	if err := os.Remove(filepath.Join(e.home, sessions.Dir(bot.ID), "listed_"+id+".jsonl")); err != nil {
		t.Fatal(err)
	}
	check(inv.Read, earlier) // the listed path disappeared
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
