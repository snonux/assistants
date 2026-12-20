//go:build linux

package vault

import (
	"errors"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"syscall"
	"testing"
)

func TestLocalKeyWriteFailure(t *testing.T) {
	const childDir = "ASSISTANTS_TEST_VAULT_WRITE_FAILURE_DIR"
	dir := os.Getenv(childDir)
	if dir == "" {
		// Limit file size only in the child so the fault does not affect
		// other tests or the test runner.
		cmd := exec.Command(os.Args[0], "-test.run=^TestLocalKeyWriteFailure$")
		cmd.Env = append(os.Environ(), childDir+"="+t.TempDir())
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("vault write failure check: %v\n%s", err, output)
		}
		return
	}

	signal.Ignore(syscall.SIGXFSZ)
	var limit syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_FSIZE, &limit); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &syscall.Rlimit{Max: limit.Max}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		// The instrumented child flushes its coverage after the test.
		if err := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &limit); err != nil {
			t.Error(err)
		}
	})
	keyFile := filepath.Join(dir, "vault.key")
	store, err := Open(filepath.Join(dir, "vault"), "", keyFile, nil)
	if store != nil || !errors.Is(err, syscall.EFBIG) {
		t.Fatalf("Open should return the write error and no store, got store=%t err=%v", store != nil, err)
	}
	if _, err := os.Lstat(keyFile); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("incomplete key should be removed, stat error=%v", err)
	}
}
