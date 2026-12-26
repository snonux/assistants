package replica

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"git.buetow.org/assistants/internal/journal"
)

type files map[string]string

func (f files) Keys() ([]string, error) { return slices.Collect(maps.Keys(f)), nil }
func (f files) Read(k string) ([]byte, error) {
	v, ok := f[k]
	if !ok {
		return nil, nil
	}
	return []byte(v), nil
}
func (f files) Replace(k, h string, data []byte) error {
	old, _ := f.Read(k)
	if Hash(old) != h {
		return ErrChanged
	}
	f[k] = string(data)
	return nil
}
func node(t *testing.T, f files) *Node {
	t.Helper()
	j, err := journal.Open(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { j.Close() })
	n, err := New(j, f)
	if err != nil {
		t.Fatal(err)
	}
	return n
}
func run(t *testing.T, s *Sync) Status {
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

func TestIndependentAndConcurrent(t *testing.T) {
	a, b := files{"memory/a": "one"}, files{"memory/b": "two"}
	s := &Sync{Local: node(t, a), Remote: node(t, b)}
	calls := 0
	s.Review = func(_ context.Context, k string, base, x, y []byte) (string, error) {
		if string(base) != "one" {
			t.Fatal("missing common base")
		}
		calls++
		return "draft", nil
	}
	st := run(t, s)
	if !maps.Equal(a, b) || st.Received != 1 || st.Sent != 1 {
		t.Fatal(a, b, st)
	}
	a["memory/a"] = "A"
	b["memory/a"] = "B"
	st = run(t, s)
	if len(st.Conflicts) != 1 || st.Conflicts[0].Proposal != "draft" {
		t.Fatal(st)
	}
	decision := Resolution{ID: st.Conflicts[0].ID, Choose: "edit", Text: "combined"}
	run(t, s)
	if calls != 1 || a["memory/a"] != "A" || b["memory/a"] != "B" {
		t.Fatal("automatic overwrite or repeated charge")
	}
	b["memory/a"] = "B2"
	if err := s.Resolve(t.Context(), decision); !errors.Is(err, ErrChanged) {
		t.Fatal(err)
	}
	st = run(t, s)
	if len(st.Conflicts) != 1 || calls != 2 {
		t.Fatal(st)
	}
	decision.ID = st.Conflicts[0].ID
	if err := s.Resolve(t.Context(), decision); err != nil {
		t.Fatal(err)
	}
	st = run(t, s)
	if len(st.Conflicts) != 0 || !maps.Equal(a, b) || a["memory/a"] != "combined" || st.Sent+st.Received != 0 {
		t.Fatal(a, b, st)
	}
	delete(b, "memory/a")
	st = run(t, s)
	if len(st.Conflicts) != 1 || a["memory/a"] != "combined" || len(b) != 1 || calls != 2 {
		t.Fatal("deletion must await review", a, b, st)
	}
}

func TestPendingRecoveryAndIdempotence(t *testing.T) {
	f := files{}
	n := node(t, f)
	h := Head{Hash: Hash([]byte("one")), Clock: Clock{"source": 3}, Changed: time.Now()}
	b, _ := json.Marshal(h)
	if _, err := n.j.DB.Exec("INSERT INTO pending VALUES(?,?)", "x", b); err != nil {
		t.Fatal(err)
	}
	f["x"] = "one"
	m, err := n.List(t.Context())
	if err != nil || !m.Items["x"].equal(h) {
		t.Fatal(m, err)
	}
	w := Write{Key: "x", Next: h, Data: []byte("one")}
	if err = n.Apply(t.Context(), w); err != nil {
		t.Fatal(err)
	}
	w.Data = []byte("other")
	if err = n.Apply(t.Context(), w); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	f["x"] = "local"
	w.Data = []byte("one")
	if err = n.Apply(t.Context(), w); !errors.Is(err, ErrChanged) {
		t.Fatal(err)
	}
}

func TestPrivateTransport(t *testing.T) {
	a, b := files{"memory/a": "one"}, files{"memory/b": "two"}
	local, peer := node(t, a), node(t, b)
	srv := httptest.NewUnstartedServer(peer.Handler(func() bool { return true }))
	// Use a test certificate with both usages, generated in the test fixture.
	clientTLS, serverTLS := pair(t)
	srv.TLS = serverTLS
	srv.StartTLS()
	defer srv.Close()
	endpoint, err := Connect(srv.URL, local.j.Origin, clientTLS)
	if err != nil {
		t.Fatal(err)
	}
	s := &Sync{Local: local, Remote: endpoint}
	run(t, s)
	if !maps.Equal(a, b) {
		t.Fatal(a, b)
	}
	srv.Close()
	if err = s.Run(t.Context()); err == nil {
		t.Fatal("expected disconnect")
	}
	st, _ := s.Status()
	if !st.Offline {
		t.Fatal(st)
	}
}

type busyFiles struct{ files }

func (f busyFiles) Read(k string) ([]byte, error) {
	if k == "memory/busy" {
		return nil, ErrChanged
	}
	return f.files.Read(k)
}

func TestBusyIsNotDeletion(t *testing.T) {
	a, b := files{"memory/busy": "old"}, files{}
	s := &Sync{Local: node(t, a), Remote: node(t, b)}
	run(t, s)
	b["memory/busy"] = "new"
	a["memory/ready"] = "ok"
	s.Remote.(*Node).files = busyFiles{b}
	if err := s.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	st, err := s.Status()
	if err != nil {
		t.Fatal(err)
	}
	if st.Deferred != 1 || a["memory/busy"] != "old" || b["memory/ready"] != "ok" || len(st.Conflicts) != 0 {
		t.Fatal(st)
	}
	s.Remote.(*Node).files = b
	run(t, s)
	if !maps.Equal(a, b) {
		t.Fatal(a, b)
	}
}

func TestReviewBudgetAndArchivedVersions(t *testing.T) {
	a, b := files{"memory/doc": "left"}, files{"memory/doc": "right"}
	s := &Sync{Local: node(t, a), Remote: node(t, b)}
	calls := 0
	s.Review = func(context.Context, string, []byte, []byte, []byte) (string, error) { calls++; return "draft", nil }
	id := run(t, s).Conflicts[0].ID
	for range 11 {
		b["memory/doc"] += "!"
		run(t, s)
	}
	if calls != 10 {
		t.Fatal(calls)
	}
	var left, right []byte
	if err := s.Local.j.DB.QueryRow("SELECT local,remote FROM originals WHERE id=?", id).Scan(&left, &right); err != nil || string(left) != "left" || string(right) != "right" {
		t.Fatal("lost originals", err)
	}
}
