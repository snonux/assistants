package replica

import (
	"bytes"
	"encoding/json"
	"errors"
	"log"
	"strings"
	"testing"
)

func captureSyncLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	old := log.Writer()
	t.Cleanup(func() { log.SetOutput(old) })
	var buf bytes.Buffer
	log.SetOutput(&buf)
	return &buf
}

type fullFiles struct{ files }

func (fullFiles) Full() bool { return true }

type brokenInventory struct {
	files
	err error
}

func (b brokenInventory) Inventory() (Inventory, error) {
	return Inventory{}, errors.Join(errors.New("private credentials"), b.err)
}

func TestSyncLogsChangedFailure(t *testing.T) {
	buf := captureSyncLog(t)
	a, b := node(t, files{}), node(t, files{})
	b.files = fullFiles{files{}}
	s := &Sync{Local: a, Remote: b}
	for range 2 {
		if err := s.Run(t.Context()); !errors.Is(err, ErrInvalid) {
			t.Fatal(err)
		}
	}
	if strings.Count(buf.String(), "mode mismatch") != 1 {
		t.Fatalf("want one mode mismatch, got %q", buf)
	}
	a.files = brokenInventory{err: ErrChanged}
	if err := s.Run(t.Context()); err == nil {
		t.Fatal("expected inventory failure")
	}
	a.files = brokenInventory{err: ErrOffline}
	if err := s.Run(t.Context()); !errors.Is(err, ErrOffline) {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), "local inventory: "+ErrChanged.Error()) ||
		!strings.Contains(buf.String(), "local inventory: "+ErrOffline.Error()) ||
		strings.Contains(buf.String(), "private credentials") {
		t.Fatalf("want safe reason for changed failure, got %q", buf)
	}
	a.files, b.files = files{}, files{}
	run(t, s)
	a.files = brokenInventory{err: ErrOffline}
	if err := s.Run(t.Context()); err == nil || strings.Count(buf.String(), ErrOffline.Error()) != 2 {
		t.Fatalf("failure after recovery missing from %q", buf)
	}
}

func TestSyncLogsDeferredKeysOnlyOnServer(t *testing.T) {
	buf := captureSyncLog(t)
	a := files{"memory/a": "private text", "memory/write": "private text"}
	b := files{"memory/b": "private text"}
	local, peer := node(t, a), node(t, b)
	local.files = faulty{files: a, unreadable: "memory/a"}
	peer.files = faulty{files: b, unreadable: "memory/b", refused: "memory/write"}
	s := &Sync{Local: local, Remote: peer}
	for range 2 {
		if err := s.Run(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	st, err := s.Status()
	if err != nil || st.Deferred != 3 {
		t.Fatal(st, err)
	}
	raw, err := json.Marshal(st)
	if err != nil || bytes.Contains(raw, []byte("memory/")) {
		t.Fatal(string(raw), err)
	}
	for _, k := range []string{"memory/a", "memory/b", "memory/write"} {
		if strings.Count(buf.String(), k) != 1 {
			t.Errorf("want one log entry for %s, got %q", k, buf)
		}
	}
	if strings.Contains(buf.String(), "private text") || strings.Contains(buf.String(), "bot not found") {
		t.Fatalf("logged contents or raw error: %q", buf)
	}
}
