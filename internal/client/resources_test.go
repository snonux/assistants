package client

import (
	"bytes"
	"errors"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestResourcesBotsAndFilesHitTheDocumentedRoutes(t *testing.T) {
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got = append(got, r.Method+" "+r.URL.RequestURI()+" "+string(b))
		switch {
		case r.URL.Path == "/api/skills":
			io.WriteString(w, `{"skills":[{"name":"cook","content":"# cook"}]}`)
		case r.URL.Path == "/api/prompts":
			io.WriteString(w, `{"prompts":[{"name":"remember","content":"x"}]}`)
		case r.URL.Path == "/api/files" && r.URL.Query().Get("path") == "bots/b":
			io.WriteString(w, `{"path":"bots/b","entries":[{"name":"memory","dir":true},{"name":"MEMORY.md","size":12}]}`)
		case r.URL.Path == "/api/files" && r.URL.Query().Get("path") == "gone":
			w.WriteHeader(404)
			io.WriteString(w, `{"error":"not found","code":"not_found"}`)
		case r.URL.Path == "/api/files":
			// A file whose content is JSON must still be a file.
			w.Header().Set("Content-Disposition", `attachment; filename="x.json"`)
			io.WriteString(w, `{"path":"trick","entries":[]}`)
		case r.URL.Path == "/api/bots/b/duplicate":
			io.WriteString(w, `{"id":"b2","name":"Ada copy"}`)
		case r.URL.Path == "/api/bots/b":
			io.WriteString(w, `{"id":"b","name":"Ada","thinking":"low"}`)
		default:
			io.WriteString(w, `{}`)
		}
	}))
	defer srv.Close()
	c := New(srv.URL, "tok")

	if list, err := c.Resources("skills"); err != nil || len(list) != 1 || list[0].Name != "cook" {
		t.Errorf("skills = %+v, %v", list, err)
	}
	if list, err := c.Resources("prompts"); err != nil || len(list) != 1 || list[0].Content != "x" {
		t.Errorf("prompts = %+v, %v", list, err)
	}
	if _, err := c.Resources("bots"); err == nil {
		t.Error("an unknown kind must not become a request")
	}
	if err := c.PutResource("skills", "cook", "new"); err != nil || got[len(got)-1] != `PUT /api/skills/cook {"content":"new"}` {
		t.Errorf("PutResource: %v, %s", err, got[len(got)-1])
	}
	if err := c.DeleteResource("prompts", "remember"); err != nil || got[len(got)-1] != `DELETE /api/prompts/remember ` {
		t.Errorf("DeleteResource: %v, %s", err, got[len(got)-1])
	}
	dir, file, err := c.Browse("bots/b")
	if err != nil || file != nil || dir == nil || len(dir.Entries) != 2 || !dir.Entries[0].Dir {
		t.Errorf("Browse dir = %+v, %q, %v", dir, file, err)
	}
	dir, file, err = c.Browse("bots/b/x.json")
	if err != nil || dir != nil || string(file) != `{"path":"trick","entries":[]}` {
		t.Errorf("Browse file = %+v, %q, %v", dir, file, err)
	}
	var apiErr *Error
	if _, _, err = c.Browse("gone"); !errors.As(err, &apiErr) || apiErr.Status != 404 || apiErr.Message != "not found" {
		t.Errorf("Browse gone = %v", err)
	}
	if b, err := c.DuplicateBot("b"); err != nil || b.ID != "b2" || got[len(got)-1] != "POST /api/bots/b/duplicate " {
		t.Errorf("DuplicateBot = %+v, %v", b, err)
	}
	if b, err := c.GetBot("b"); err != nil || b.Thinking != "low" {
		t.Errorf("GetBot = %+v, %v", b, err)
	}
	if err := c.PutAvatar("b", []byte("PNG")); err != nil || got[len(got)-1] != "PUT /api/bots/b/avatar PNG" {
		t.Errorf("PutAvatar: %v, %s", err, got[len(got)-1])
	}
}

func TestInfoReadinessProvidersAndBudget(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"api":1,"ready":false,"providers":{"ollama":false,"openrouter":false},
			"usage":{"requests":30,"tokens":900},"limits":{"requests":100,"tokens":1000},"resets_at":"2026-12-19T00:00:00Z"}`)
	}))
	defer srv.Close()
	info, err := New(srv.URL, "t").Info()
	if err != nil || !info.Starting() || !info.NoProvider() || info.ResetsAt.IsZero() {
		t.Fatalf("info = %+v, %v", info, err)
	}
	if share, ok := info.Used(); !ok || share != 0.9 { // the token share is the larger one
		t.Errorf("Used = %v, %v", share, ok)
	}
	var old Info // a server that says nothing about any of it
	if _, ok := old.Used(); ok || old.Starting() || old.NoProvider() {
		t.Error("an old server is ready, has providers and no meter")
	}
}

func TestModelFlagsAndAuthErrors(t *testing.T) {
	if f := (Model{Vision: true, WebBuiltin: true}).Flags(); f != "sees images, web built in" {
		t.Error(f)
	}
	if f := (Model{Simulated: true}).Flags(); f != "text only, simulated" {
		t.Error(f)
	}
	if !IsAuth(&Error{Status: 401}) || !IsAuth(&Error{Status: 403}) || IsAuth(&Error{Status: 404}) || IsAuth(errors.New("x")) {
		t.Error("IsAuth")
	}
}

func TestUploadFileRefusesMoreThan25MBBeforeSending(t *testing.T) {
	sent := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sent++
		io.WriteString(w, `{"id":"u1","name":"scan.pdf","kind":"document","extracted":false}`)
	}))
	defer srv.Close()
	c := New(srv.URL, "t")
	big := filepath.Join(t.TempDir(), "big.bin")
	f, _ := os.Create(big)
	_ = f.Truncate(MaxUpload + 1) // sparse: no 25 MB are written
	f.Close()
	if _, err := c.UploadFile(big); !errors.Is(err, ErrTooLarge) || sent != 0 {
		t.Errorf("err = %v, requests = %d", err, sent)
	}
	small := filepath.Join(t.TempDir(), "scan.pdf")
	_ = os.WriteFile(small, []byte("%PDF"), 0o600)
	up, err := c.UploadFile(small)
	if err != nil || !up.NoText() || sent != 1 {
		t.Errorf("up = %+v, %v", up, err)
	}
	if id, err := c.Upload(small); err != nil || id != "u1" {
		t.Errorf("Upload = %q, %v", id, err)
	}
}

// noisy is a picture that does not compress: its file is large.
func noisy(w, h int) image.Image {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	r := rand.New(rand.NewSource(1))
	r.Read(img.Pix)
	for i := 3; i < len(img.Pix); i += 4 {
		img.Pix[i] = 255
	}
	return img
}

func TestShrinkImageScalesLargePhotosAndLeavesTheRest(t *testing.T) {
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, noisy(3000, 1500), &jpeg.Options{Quality: 95}); err != nil {
		t.Fatal(err)
	}
	name, out := ShrinkImage("holiday.JPEG", buf.Bytes())
	cfg, format, err := image.DecodeConfig(bytes.NewReader(out))
	if err != nil || format != "jpeg" || cfg.Width != 2000 || cfg.Height != 1000 || name != "holiday.jpg" || len(out) >= buf.Len() {
		t.Errorf("%s %dx%d %s, %d → %d bytes, %v", name, cfg.Width, cfg.Height, format, buf.Len(), len(out), err)
	}
	buf.Reset()
	_ = png.Encode(&buf, noisy(40, 40))
	if n, o := ShrinkImage("icon.png", buf.Bytes()); n != "icon.png" || !bytes.Equal(o, buf.Bytes()) {
		t.Error("a small picture must stay as it is")
	}
	text := bytes.Repeat([]byte("not a picture "), 100_000)
	if n, o := ShrinkImage("notes.txt", text); n != "notes.txt" || !bytes.Equal(o, text) {
		t.Error("what is not a picture must stay as it is")
	}
}
