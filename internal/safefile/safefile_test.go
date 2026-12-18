package safefile

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestOpenRefusesWhatIsNotAFile(t *testing.T) {
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "file"), []byte("x"), 0o644)
	_ = os.Mkdir(filepath.Join(dir, "sub"), 0o755)
	if err := syscall.Mkfifo(filepath.Join(dir, "fifo"), 0o644); err != nil {
		t.Skip("no FIFOs here:", err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()

	done := make(chan error, 1)
	go func() { _, _, err := Open(root, "fifo"); done <- err }()
	select {
	case err := <-done:
		if !errors.Is(err, ErrNotRegular) {
			t.Errorf("fifo: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("opening a FIFO blocks")
	}
	if f, st, err := Open(root, "file"); err != nil || st.Size() != 1 {
		t.Errorf("file: %v", err)
	} else {
		f.Close()
	}
	if _, _, err := Open(root, "sub"); !errors.Is(err, ErrNotRegular) {
		t.Errorf("a directory through Open: %v", err)
	}
	if f, st, err := OpenOrDir(root, "sub"); err != nil || !st.IsDir() {
		t.Errorf("a directory through OpenOrDir: %v", err)
	} else {
		f.Close()
	}
}
