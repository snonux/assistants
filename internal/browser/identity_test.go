package browser

import (
	"errors"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func TestPoolIsolatesBotScratchGroups(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("requires the browser container's ownership capabilities")
	}
	scratch, err := os.MkdirTemp("", "browser-identity-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(scratch) })
	p, err := NewPool(Config{Scratch: scratch, UserAgent: "test", MaxUpload: 1024}, log.New(io.Discard, "", 0))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Close)
	var stores []*fileStore
	var uploads []*Upload
	groups := map[uint32]bool{}
	for _, bot := range []string{"first", "second"} {
		m, err := p.manager(bot, true)
		if err != nil {
			t.Fatal(err)
		}
		stat, err := os.Stat(m.cfg.Scratch)
		if err != nil {
			t.Fatal(err)
		}
		gid := stat.Sys().(*syscall.Stat_t).Gid
		if gid == 0 || groups[gid] || stat.Mode().Perm() != 0o710 {
			t.Fatalf("bot directory must have its own traversal group: gid=%d mode=%o", gid, stat.Mode().Perm())
		}
		groups[gid] = true
		store, err := newFileStore(filepath.Join(m.cfg.Scratch, "chat"), m.cfg)
		if err != nil {
			t.Fatal(err)
		}
		upload, err := store.store("fixture.txt", strings.NewReader("private fixture"))
		if err != nil {
			t.Fatal(err)
		}
		stores = append(stores, store)
		uploads = append(uploads, upload)
	}
	checks := []struct {
		uid  uint32
		path string
		want string
	}{
		{stores[0].uid, uploads[0].path, "private fixture"},
		{stores[0].uid, uploads[1].path, "permission denied"},
	}
	for _, check := range checks {
		cmd := exec.Command("/proc/self/exe", "-test.run=^TestBrowserReadFixture$")
		cmd.SysProcAttr = &syscall.SysProcAttr{Credential: browserCredential(check.uid)}
		cmd.Env = []string{"BROWSER_READ_FIXTURE=" + check.path}
		out, err := cmd.CombinedOutput()
		if err != nil || string(out) != check.want {
			t.Fatalf("read fixture as uid %d: %q, %v; want %q", check.uid, out, err, check.want)
		}
	}
}

func TestBrowserReadFixture(t *testing.T) {
	path := os.Getenv("BROWSER_READ_FIXTURE")
	if path == "" {
		return
	}
	data, err := os.ReadFile(path)
	switch {
	case errors.Is(err, os.ErrPermission):
		os.Stdout.WriteString("permission denied")
	case err != nil:
		t.Fatal(err)
	default:
		os.Stdout.Write(data)
	}
	os.Exit(0)
}
