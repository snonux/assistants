package workspace

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func project(t *testing.T) (string, *Workspace) {
	t.Helper()
	dir := t.TempDir()
	w, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(w.Close)
	return dir, w
}

func TestFilesAndConflicts(t *testing.T) {
	dir, w := project(t)
	call := func(tool, args string) string { return w.Call(t.Context(), "local_"+tool, []byte(args)) }
	for _, test := range []struct{ tool, args, want string }{
		{"write", `{"path":".notes","content":"first\nsecond"}`, "Saved"},
		{"list", `{"path":"."}`, ".notes"},
		{"search", `{"path":".","query":"SECOND"}`, ".notes:2: second"},
		{"write", `{"path":".notes","content":"replace"}`, "Read"},
		{"read", `{"path":".notes","start":2,"limit":1}`, "second"},
		{"edit", `{"path":".notes","old":"first","new":"third"}`, "Saved"},
		{"read", `{"path":".notes"}`, "third\nsecond"},
	} {
		if result := call(test.tool, test.args); !strings.Contains(result, test.want) {
			t.Fatalf("%s = %q", test.tool, result)
		}
	}
	f := filepath.Join(dir, ".notes")
	if err := os.WriteFile(f, []byte("concurrent"), 0600); err != nil {
		t.Fatal(err)
	}
	if got := call("write", `{"path":".notes","content":"stale"}`); !strings.Contains(got, "Read") {
		t.Fatal(got)
	}
	if got := call("read", `{"path":".notes"}`); got != "concurrent" {
		t.Fatal(got)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	w.Call(ctx, "local_write", []byte(`{"path":"cancelled","content":"no"}`))
	if _, err := os.Stat(filepath.Join(dir, "cancelled")); !os.IsNotExist(err) {
		t.Fatal(err)
	}
}

func TestWorkspaceLimits(t *testing.T) {
	dir, w := project(t)
	for name, text := range map[string]string{".env": "private", "data": "-----BEGIN PRIVATE KEY-----", "binary": "private\x00", "credentials.json": "private"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(".env", filepath.Join(dir, "alias")); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(filepath.Join(dir, ".env"), filepath.Join(dir, "alias2")); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"../outside", "/etc/passwd", "data", "binary", "credentials.json", ".git/hooks/a", ".ssh/config", ".env", "alias", "alias2"} {
		args, _ := json.Marshal(Args{Path: p})
		if got := w.Call(t.Context(), "local_read", args); !strings.HasPrefix(got, denied) {
			t.Errorf("%s read: %s", p, got)
		}
	}
	if got := w.Call(t.Context(), "local_search", []byte(`{"query":"private"}`)); !strings.HasPrefix(got, "(empty)\n[not searched") {
		t.Error(got)
	}
	for _, p := range []string{"../escape", ".envrc", "/tmp/absolute", ".git", "alias", "foo/../alias"} {
		content := "test"
		args, _ := json.Marshal(Args{Path: p, Content: &content})
		if got := w.Call(t.Context(), "local_write", args); strings.HasPrefix(got, "Saved") {
			t.Error(got)
		}
	}
}
