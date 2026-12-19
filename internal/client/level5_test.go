package client

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

// The routes of a picture for a bot that does not exist yet.
func TestDraftAvatarRoutes(t *testing.T) {
	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		seen = append(seen, r.Method+" "+r.URL.Path+" "+string(body))
		if r.Method == "GET" {
			io.WriteString(w, "\x89PNG")
			return
		}
		io.WriteString(w, `{"prompt":"A portrait","preview":"p 1"}`)
	}))
	defer srv.Close()
	c := New(srv.URL, "t")
	if got, err := c.DraftAvatarPrompt("Ada", "Tutor", "A tutor."); err != nil || got != "A portrait" {
		t.Errorf("prompt: %q %v", got, err)
	}
	preview, err := c.GenerateDraftAvatar("A portrait")
	if err != nil || preview != "p 1" {
		t.Fatalf("generate: %q %v", preview, err)
	}
	if data, err := c.DraftAvatarPreview(preview); err != nil || string(data) != "\x89PNG" {
		t.Errorf("preview: %q %v", data, err)
	}
	want := []string{`POST /api/avatar/prompt {"name":"Ada","persona":"A tutor.","role":"Tutor"}`, `POST /api/avatar/generate {"prompt":"A portrait"}`, "GET /api/avatar/preview/p 1 "}
	for i, w := range want {
		if i >= len(seen) || seen[i] != w {
			t.Errorf("request %d: got %q, want %q", i, seen, w)
		}
	}
}
