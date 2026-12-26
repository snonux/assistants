package replica

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// faulty is a dataset with one object that cannot be read or written.
type faulty struct {
	files
	unreadable, refused string
}

func (f faulty) Read(k string) ([]byte, error) {
	if k == f.unreadable {
		return nil, errors.New("permission denied")
	}
	return f.files.Read(k)
}

func (f faulty) Replace(k, h string, data []byte) error {
	if k == f.refused {
		return errors.New("bot not found")
	}
	return f.files.Replace(k, h, data)
}

func overTLS(t *testing.T, local, peer *Node) *remote {
	t.Helper()
	srv := httptest.NewUnstartedServer(peer.Handler(func() bool { return true }))
	client, server := pair(t)
	srv.TLS = server
	srv.StartTLS()
	t.Cleanup(srv.Close)
	r, err := Connect(srv.URL, local.j.Origin, client)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// deferredOnly runs a pass that must leave out exactly one object.
func deferredOnly(t *testing.T, s *Sync) {
	t.Helper()
	if err := s.Run(t.Context()); err != nil {
		t.Fatal("the pass ended at one object:", err)
	}
	st, err := s.Status()
	if err != nil || st.Deferred != 1 || st.Offline || st.ConflictCount != 0 {
		t.Fatal(st, err)
	}
}

func TestRefusedObjectDoesNotEndThePass(t *testing.T) {
	a, b := files{"memory/a": "one", "memory/b": "two"}, files{}
	local, peer := node(t, a), node(t, b)
	peer.files = faulty{files: b, refused: "memory/a"}
	s := &Sync{Local: local, Remote: overTLS(t, local, peer)}
	deferredOnly(t, s)
	if b["memory/b"] != "two" {
		t.Fatal("the object after the refused one is missing", b)
	}
	peer.files = b
	run(t, s)
	if !maps.Equal(a, b) {
		t.Fatal("not made up for", b)
	}
}

func TestUnreadableObjectIsDeferred(t *testing.T) {
	a, b := files{"memory/a": "one"}, files{}
	s := &Sync{Local: node(t, a), Remote: node(t, b)}
	run(t, s)
	a["memory/b"] = "two"
	s.Local.files = faulty{files: a, unreadable: "memory/a"}
	deferredOnly(t, s)
	if b["memory/a"] != "one" || b["memory/b"] != "two" {
		t.Fatal("an unreadable file is neither deleted nor in the way", b)
	}
}

func TestOversizedConflictLeavesTheBudget(t *testing.T) {
	big := strings.Repeat("x", 70000)
	a, b := files{"memory/a": big, "memory/b": "left"}, files{"memory/a": big + "2", "memory/b": "right"}
	s := &Sync{Local: node(t, a), Remote: node(t, b)}
	calls := 0
	s.Auto = func(_ context.Context, k string, base, x, y []byte) (string, error) {
		if _, err := comparison(k, base, x, y); err != nil {
			return "", err
		}
		calls++
		return "", ErrOffline
	}
	for range maxReviews + 4 {
		run(t, s)
	}
	if calls != maxReviews {
		t.Fatal("provider calls:", calls)
	}
	// The journal writes behind: closing it is what waits for the rest.
	limits := func() (n int) {
		_ = s.Local.j.DB.QueryRow("SELECT count(*) FROM events WHERE kind='sync.review_limit'").Scan(&n)
		return n
	}
	for end := time.Now().Add(5 * time.Second); limits() == 0 && time.Now().Before(end); {
		time.Sleep(5 * time.Millisecond)
	}
	if n := limits(); n != 1 {
		t.Fatal("the limit is to be told once a day, not", n)
	}
}

type merging struct {
	files
	err error
}

func (m *merging) Merge(_ string, _, x, y []byte, _ bool) ([]byte, error) {
	return []byte(string(x) + string(y)), m.err
}

func TestInterruptedMergeIsTriedAgain(t *testing.T) {
	a, b := files{"state/x": "1", "memory/x": "1"}, files{"state/x": "2", "memory/x": "2"}
	s := &Sync{Local: node(t, a), Remote: node(t, b)}
	m := &merging{a, errors.New("interrupted")}
	s.Local.files = m
	if err := s.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	m.err = nil
	st := run(t, s)
	if a["state/x"] != "12" || b["state/x"] != "12" {
		t.Fatal("still in conflict", a, b)
	}
	if st.ConflictCount != 1 || a["memory/x"] != "1" || b["memory/x"] != "2" {
		t.Fatal("what the owner decides was merged", st)
	}
}

func TestMailCallsRunSideBySide(t *testing.T) {
	a, b := node(t, files{}), node(t, files{})
	b.Mail = NewMailRelay()
	r := overTLS(t, a, b)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	begun, release := make(chan struct{}), make(chan struct{})
	served := make(chan struct{})
	go func() {
		defer close(served)
		r.ServeMail(ctx, func(_ context.Context, id, _ string, _ json.RawMessage) (string, error) {
			if id == "slow" {
				close(begun)
				<-release
			}
			return id, nil
		})
	}()
	slow := make(chan error, 1)
	go func() { _, err := b.Mail.Call(ctx, "slow", "mail", 1); slow <- err }()
	<-begun
	if text, err := b.Mail.Call(ctx, "quick", "mail", 1); err != nil || text != "quick" {
		t.Error("the second request waits for the first:", err)
	}
	close(release)
	if err := <-slow; err != nil {
		t.Error("slow request:", err)
	}
	cancel()
	<-served
}
