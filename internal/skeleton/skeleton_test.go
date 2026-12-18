package skeleton

import (
	"os"
	"path/filepath"
	"testing"
)

func write(t *testing.T, file, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func read(file string) string {
	data, _ := os.ReadFile(file)
	return string(data)
}

// An upgrade replaces the pi configuration, updates untouched defaults
// and keeps what the user edited or added.
func TestUpgradeKeepsUserSkills(t *testing.T) {
	src, dst := t.TempDir(), t.TempDir()
	write(t, src+"/pi/models.json", "v1")
	write(t, src+"/skills/bots/SKILL.md", "bots v1")
	write(t, src+"/prompts/remember.md", "remember v1")
	if err := Sync(src, dst); err != nil {
		t.Fatal(err)
	}
	write(t, dst+"/prompts/remember.md", "my own remember") // edited by the user
	write(t, dst+"/skills/mine/SKILL.md", "my skill")       // added by the user
	write(t, dst+"/pi/stray.json", "left behind")

	write(t, src+"/pi/models.json", "v2")
	write(t, src+"/skills/bots/SKILL.md", "bots v2")
	write(t, src+"/prompts/remember.md", "remember v2")
	write(t, src+"/prompts/memory.md", "memory v2")
	if err := Sync(src, dst); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"/pi/models.json":       "v2",
		"/pi/stray.json":        "",
		"/skills/bots/SKILL.md": "bots v2",
		"/skills/mine/SKILL.md": "my skill",
		"/prompts/remember.md":  "my own remember",
		"/prompts/memory.md":    "memory v2",
	}
	for file, content := range want {
		if got := read(dst + file); got != content {
			t.Errorf("%s: %q, want %q", file, got, content)
		}
	}
}
