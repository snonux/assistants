package bots

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeHome records what the store asked the runner to do.
type fakeHome struct{ ops []string }

func (f *fakeHome) Mkdir(p string) error           { f.ops = append(f.ops, "mkdir "+p); return nil }
func (f *fakeHome) Write(p string, _ []byte) error { f.ops = append(f.ops, "write "+p); return nil }
func (f *fakeHome) Rename(a, b string) error       { f.ops = append(f.ops, "rename "+a+" "+b); return nil }

func store(t *testing.T) (*Store, *fakeHome, string) {
	t.Helper()
	dir := t.TempDir()
	home := &fakeHome{}
	s, err := NewStore(dir, home)
	if err != nil {
		t.Fatal(err)
	}
	return s, home, dir
}

func TestProfileExistsDistinguishesAbsenceFromAnUnavailableStore(t *testing.T) {
	s, _, _ := store(t)
	b, err := s.Create(Bot{Name: "Ada"})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(s.file(b.ID), []byte("{"), 0o644); err != nil {
		t.Fatal(err)
	}
	if present, err := s.ProfileExists(b.ID); err != nil || !present {
		t.Fatalf("malformed profile: exists=%t, err=%v", present, err)
	}
	if err := os.Remove(s.file(b.ID)); err != nil {
		t.Fatal(err)
	}
	if present, err := s.ProfileExists(b.ID); err != nil || present {
		t.Fatalf("missing profile: exists=%t, err=%v", present, err)
	}
	if err := os.Rename(s.dir, s.dir+"-offline"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ProfileExists(b.ID); err == nil {
		t.Fatal("an unavailable store looked like a deleted profile")
	}
}

func TestCreateUpdateDelete(t *testing.T) {
	s, home, dir := store(t)
	b, err := s.Create(Bot{Name: " Ada ", Persona: "terse"})
	if err != nil {
		t.Fatal(err)
	}
	if b.Name != "Ada" || b.Model != DefaultModel || b.Thinking != "off" || b.Skills == nil {
		t.Errorf("defaults: %+v", b)
	}
	if len(home.ops) != 3 || home.ops[2] != "write bots/"+b.ID+"/MEMORY.md" {
		t.Errorf("home ops: %v", home.ops)
	}
	created := b.Created
	u, err := s.Update(b.ID, func(x *Bot) { x.Name = "Ada 2"; x.ID = "other"; x.Created = created.AddDate(1, 0, 0) })
	if err != nil || u.Name != "Ada 2" || u.ID != b.ID || !u.Created.Equal(created) {
		t.Fatalf("update: %+v %v", u, err)
	}
	if _, err := s.Update(b.ID, func(x *Bot) { x.Model = "--api-key x" }); err == nil {
		t.Error("accepted a model that is a flag")
	}
	if err := s.Delete(b.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(b.ID); err != ErrNotFound {
		t.Errorf("after delete: %v", err)
	}
	trash, _ := os.ReadDir(filepath.Join(dir, "trash"))
	if len(trash) != 1 || !strings.HasSuffix(trash[0].Name(), b.ID) {
		t.Errorf("trash: %v", trash)
	}
	if last := home.ops[len(home.ops)-1]; !strings.HasPrefix(last, "rename bots/"+b.ID+" trash/") {
		t.Errorf("home not trashed: %s", last)
	}
}

func TestSeedOnce(t *testing.T) {
	s, _, _ := store(t)
	for i := 0; i < 2; i++ {
		if err := s.Seed(DefaultModel); err != nil {
			t.Fatal(err)
		}
	}
	if list, _ := s.List(); len(list) != 1 || !list[0].Web {
		t.Fatalf("seed: %+v", list)
	}
}

func pngBytes(w, h int) []byte {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for x := 0; x < w; x++ {
		img.Set(x, h/2, color.RGBA{255, 0, 0, 255})
	}
	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	return buf.Bytes()
}

func TestAvatar(t *testing.T) {
	s, _, _ := store(t)
	b, _ := s.Create(Bot{Name: "Ada"})
	u, err := s.SetAvatar(b.ID, pngBytes(600, 300))
	if err != nil || u.AvatarVersion == 0 {
		t.Fatalf("set avatar: %v", err)
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(s.Avatar(b.ID)))
	if err != nil || format != "png" || cfg.Width != 256 || cfg.Height != 256 {
		t.Errorf("stored avatar: %v %s %dx%d", err, format, cfg.Width, cfg.Height)
	}
	// HTML or SVG with a script is not an image and is not stored.
	for _, bad := range []string{"<svg onload=alert(1)>", "<html><script>x</script>", ""} {
		if _, err := s.SetAvatar(b.ID, []byte(bad)); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	d, err := s.Duplicate(b.ID)
	if err != nil || d.Name != "Ada copy" || s.Avatar(d.ID) == nil {
		t.Fatalf("duplicate: %+v %v", d, err)
	}
}

// Names are counted in characters, as the error text says.
func TestNameLengthCountsCharacters(t *testing.T) {
	for name, ok := range map[string]bool{strings.Repeat("あ", 21): true, strings.Repeat("あ", 60): true, strings.Repeat("あ", 61): false, strings.Repeat("a", 61): false} {
		b := Bot{Name: name}
		if err := b.normalize(); (err == nil) != ok {
			t.Errorf("%d characters: %v", len([]rune(name)), err)
		}
	}
}
