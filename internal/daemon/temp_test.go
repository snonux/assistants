package daemon

import (
	"os"
	"runtime"
	"strings"
	"testing"
)

// No temporary chat while the proxy writes model requests to a disk,
// and none before the scratch was emptied for this server.
func TestTempOff(t *testing.T) {
	was := tempWiped.Load()
	t.Cleanup(func() { tempWiped.Store(was) })
	t.Setenv("ASSISTANTS_DEBUG_REQUESTS", "")
	tempWiped.Store(false)
	if why := tempOff(); !strings.Contains(why, "still starting") {
		t.Errorf("before the wipe: %q", why)
	}
	tempWiped.Store(true)
	if why := tempOff(); why != "" {
		t.Errorf("ready: %q", why)
	}
	t.Setenv("ASSISTANTS_DEBUG_REQUESTS", "/tmp/requests")
	if why := tempOff(); !strings.Contains(why, "ASSISTANTS_DEBUG_REQUESTS") {
		t.Errorf("while requests are recorded: %q", why)
	}
}

// The scratch must be memory: a directory on a disk is refused, with a
// sentence, and so is one that is not there.
func TestOpenScratchWantsMemory(t *testing.T) {
	if _, why := openScratch(t.TempDir() + "/missing"); !strings.Contains(why, "no scratch space") {
		t.Errorf("a missing directory: %q", why)
	}
	if runtime.GOOS != "linux" {
		return
	}
	if !memoryOnly(t.TempDir()) {
		if _, why := openScratch(t.TempDir()); !strings.Contains(why, "not memory-only") {
			t.Errorf("a directory on a disk: %q", why)
		}
	}
	if st, err := os.Stat("/dev/shm"); err == nil && st.IsDir() && memoryOnly("/dev/shm") {
		dir, err := os.MkdirTemp("/dev/shm", "assistants-test-")
		if err != nil {
			t.Skip("cannot write /dev/shm")
		}
		defer os.Remove(dir)
		root, why := openScratch(dir)
		if why != "" {
			t.Fatalf("a tmpfs: %q", why)
		}
		root.Close()
	}
}
