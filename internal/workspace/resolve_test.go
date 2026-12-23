package workspace

import (
	"os"
	"path/filepath"
	"testing"
)

// linkedHome lays a home out the way Fedora Atomic does: $HOME goes
// through a symlink, /home -> /var/home. It returns the resolved root.
func linkedHome(t *testing.T) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{"var/home/u/project", "var/home/u2", "var/log"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(filepath.Join(root, "var/home"), filepath.Join(root, "home")); err != nil {
		t.Fatal(err)
	}
	return root
}

func TestResolveRefusesHomeAndItsParents(t *testing.T) {
	root := linkedHome(t)
	for _, home := range []string{"home/u", "var/home/u", "home/u/"} {
		t.Setenv("HOME", root+"/"+home)
		for _, dir := range []string{"home/u", "var/home/u", "home", "var/home", "var", "."} {
			if got, err := Resolve(filepath.Join(root, dir)); err == nil {
				t.Errorf("HOME=%s: Resolve(%s) accepted %s", home, dir, got)
			}
		}
		if got, err := Resolve("~/"); err == nil {
			t.Errorf("HOME=%s: Resolve(~/) accepted %s", home, got)
		}
	}
}

func TestResolveAcceptsProjects(t *testing.T) {
	root := linkedHome(t)
	t.Setenv("HOME", filepath.Join(root, "home/u"))
	want := filepath.Join(root, "var/home/u/project")
	for _, dir := range []string{"~/project", filepath.Join(root, "home/u/project"), want} {
		if got, err := Resolve(dir); err != nil || got != want {
			t.Errorf("Resolve(%s) = %q, %v", dir, got, err)
		}
	}
	// A sibling that only shares the prefix of the name, and a directory
	// next to the home's parents, do not contain the home.
	for _, dir := range []string{"var/home/u2", "var/log"} {
		if _, err := Resolve(filepath.Join(root, dir)); err != nil {
			t.Errorf("Resolve(%s): %v", dir, err)
		}
	}
}
