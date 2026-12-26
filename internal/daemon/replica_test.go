package daemon

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPrivateJournal(t *testing.T) {
	base := t.TempDir()
	shared := filepath.Join(base, "home")
	if err := os.Mkdir(shared, 0700); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(base, "alias")
	if err := os.Symlink(shared, alias); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{base, shared, filepath.Join(shared, "nested"), filepath.Join(alias, "journal")} {
		if privateJournal(dir, shared) == nil {
			t.Fatal(dir)
		}
	}
	if err := privateJournal(filepath.Join(base, "journal"), shared); err != nil {
		t.Fatal(err)
	}
}
