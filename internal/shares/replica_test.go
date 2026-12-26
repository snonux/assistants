package shares

import (
	"os"
	"path/filepath"
	"testing"
)

// A server that ends while it copies a share leaves pictures without the
// share. The copy keeps its id, so the next try meets them.
func TestReplicateAfterUnfinishedCopy(t *testing.T) {
	a, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	b, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	sh := &Share{Title: "t"}
	if err := a.Create(sh, [][]byte{[]byte("picture")}); err != nil {
		t.Fatal(err)
	}
	key := fingerprint(sh.ID)
	raw, err := a.Replicate(key, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(b.photoDir(sh.ID), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(b.photoDir(sh.ID), "7"), []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Replicate(key, nil, raw); err != nil {
		t.Fatal(err)
	}
	if got, err := b.Get(sh.ID); err != nil || got.Photos != 1 {
		t.Fatal(got, err)
	}
	if left, _ := os.ReadDir(b.photoDir(sh.ID)); len(left) != 1 {
		t.Fatal("pictures of the unfinished copy are left", left)
	}
}
