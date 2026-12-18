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

// What the user deleted stays deleted; what is new in the image still
// arrives.
func TestDeletedDefaultsStayDeleted(t *testing.T) {
	src, dst := t.TempDir(), t.TempDir()
	write(t, src+"/pi/models.json", "v1")
	write(t, src+"/skills/nutrition/SKILL.md", "nutrition")
	write(t, src+"/prompts/research.md", "research")
	if err := Sync(src, dst); err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(dst + "/prompts/research.md")
	_ = os.RemoveAll(dst + "/skills/nutrition")
	write(t, src+"/prompts/new.md", "new in this image")
	for i := 0; i < 2; i++ { // twice: the decision must survive a restart
		if err := Sync(src, dst); err != nil {
			t.Fatal(err)
		}
	}
	if read(dst+"/prompts/research.md") != "" || read(dst+"/skills/nutrition/SKILL.md") != "" {
		t.Error("a deleted default came back")
	}
	if read(dst+"/prompts/new.md") != "new in this image" {
		t.Error("a file new in the image did not arrive")
	}
}
