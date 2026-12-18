package uploads

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// dirHome writes into a directory, as the runner does into the home.
type dirHome struct {
	dir       string
	converted []string
}

func (d *dirHome) Write(p string, data []byte) error {
	full := filepath.Join(d.dir, p)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		return err
	}
	return os.WriteFile(full, data, 0o644)
}

func (d *dirHome) Convert(from, to string) error {
	d.converted = append(d.converted, from)
	return d.Write(to, []byte("text of "+from))
}

func setup(t *testing.T) (*Store, *dirHome) {
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Close() })
	home := &dirHome{dir: dir}
	return NewStore(root, home, "/home/agent"), home
}

const pngHeader = "\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR"

func TestSaveAndAttach(t *testing.T) {
	s, home := setup(t)
	img, err := s.Save("../../My Photo;rm -rf.png", []byte(pngHeader))
	if err != nil {
		t.Fatal(err)
	}
	if img.Kind != "image" || img.Name != "My_Photo_rm_-rf.png" {
		t.Errorf("image: %+v", img)
	}
	doc, _ := s.Save("report.PDF", []byte("%PDF-1.4 x"))
	if doc.Kind != "document" || len(home.converted) != 1 {
		t.Errorf("document: %+v, converted %v", doc, home.converted)
	}
	// A script named like an image is not passed to the model as one.
	fake, _ := s.Save("evil.png", []byte("<script>alert(1)</script>"))
	if fake.Kind != "text" {
		t.Errorf("fake image: %+v", fake)
	}

	text, images, err := s.Attach("look", []string{img.ID, doc.ID, fake.ID}, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(images) != 1 || images[0].MimeType != "image/png" {
		t.Errorf("images: %+v", images)
	}
	for _, want := range []string{"look\n\n[Attached files:", "/home/agent/uploads/" + doc.ID + "/report.PDF (its text is in", "evil.png"} {
		if !strings.Contains(text, want) {
			t.Errorf("prompt lacks %q:\n%s", want, text)
		}
	}
	if _, _, err := s.Attach("x", []string{"../../etc"}, true); err == nil {
		t.Error("accepted a path as attachment id")
	}
	if _, err := s.Save("empty", nil); err == nil {
		t.Error("accepted an empty file")
	}
}

// An upload named like one of the store's helper files can still be
// opened and attached.
func TestHelperLikeNames(t *testing.T) {
	s, _ := setup(t)
	for _, name := range []string{"notes.extracted.txt", "a.tmp-b.txt", ".tmp-x"} {
		up, err := s.Save(name, []byte("hello"))
		if err != nil {
			t.Fatal(err)
		}
		if _, data, err := s.Open(up.ID); err != nil || string(data) != "hello" {
			t.Errorf("%s (stored as %s): %v", name, up.Name, err)
		}
		if _, _, err := s.Attach("x", []string{up.ID}, true); err != nil {
			t.Errorf("attach %s: %v", name, err)
		}
	}
}

func TestImagesOfOneMessageAreBounded(t *testing.T) {
	s, _ := setup(t)
	big := append([]byte(pngHeader), make([]byte, MaxInline/2)...)
	var ids []string
	for i := 0; i < 3; i++ {
		up, err := s.Save("p.png", big)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, up.ID)
	}
	if _, _, err := s.Attach("x", ids[:1], true); err != nil {
		t.Errorf("one picture: %v", err)
	}
	if _, _, err := s.Attach("x", ids, true); err != ErrTooLarge {
		t.Errorf("three pictures over the bound: %v", err)
	}
	// A model without vision gets none of them inline: no bound to hit.
	if _, _, err := s.Attach("x", ids, false); err != nil {
		t.Errorf("without vision: %v", err)
	}
}
