package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"git.buetow.org/assistants/internal/workspace"
)

func TestLocalDirKeepsGrantSeparate(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	root := filepath.Join(home, "project")
	other := filepath.Join(home, "other folder")
	for _, dir := range []string{root, other} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	files, err := workspace.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	defer files.Close()
	var dir LocalDir
	if !strings.Contains(dir.Change("", files), root) {
		t.Fatal("missing initial workspace")
	}
	dir.Change("../other folder", files)
	if dir.ShellDir(files) != other || dir.Path("note.txt") != filepath.Join(other, "note.txt") || dir.destination("") != other {
		t.Fatal(dir)
	}
	if files.Name() != root {
		t.Fatal("grant changed")
	}
	if err := os.WriteFile(dir.Path("note.txt"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"note.txt", "missing"} {
		dir.Change(bad, files)
		if dir.ShellDir(files) != other {
			t.Fatal(dir)
		}
	}
	dir.Change("-", files)
	if dir.ShellDir(files) != root {
		t.Fatal(dir)
	}
	dir.Change("~", files)
	if dir.ShellDir(files) != home {
		t.Fatal(dir)
	}
	dir.Change("~/other folder", nil)
	if dir.ShellDir(nil) != other {
		t.Fatal(dir)
	}
}

func TestLocalDirCommand(t *testing.T) {
	d := newDriver(t, 100)
	d.open()
	dir := t.TempDir()
	d.command("/lcd " + dir)
	if d.m.localDir.current != dir || d.m.laptop.files != nil || len(d.m.outbox) != 0 {
		t.Fatal("unexpected access or prompt")
	}
	d.m.ta.SetValue("!!pwd")
	got := d.m.submit(false)().(shellDone)
	if got.text != dir {
		t.Fatal(got.text)
	}
}
