package client

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"git.buetow.org/assistants/internal/sessions"
)

func level2Server(t *testing.T, mux *http.ServeMux) *Client {
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return New(srv.URL, "tok")
}

func TestForkReadAndUnread(t *testing.T) {
	mux := http.NewServeMux()
	var read map[string]string
	mux.HandleFunc("POST /api/bots/b/chats/c/fork", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body["entry"] == "busy" {
			w.WriteHeader(409)
			io.WriteString(w, `{"error":"a run is in flight","code":"busy"}`)
			return
		}
		w.WriteHeader(201)
		io.WriteString(w, `{"chat":{"id":"n","name":"x (branch)","forked_from":"c","unread":true,"last_answer":"2026-12-19T10:00:00Z"},"text":"hi","attachments":[{"id":"u","name":"a.png","kind":"image"}]}`)
	})
	mux.HandleFunc("POST /api/bots/b/chats/c/read", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&read)
		io.WriteString(w, `{"id":"c","unread":false}`)
	})
	mux.HandleFunc("GET /api/unread", func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"chats":[{"bot":"b","bot_name":"Ada","chat":"c","name":"n","last_preview":"p"}]}`)
	})
	c := level2Server(t, mux)
	f, err := c.Fork("b", "c", "e1")
	if err != nil || f.Chat.ID != "n" || f.Chat.ForkedFrom != "c" || !f.Chat.Unread || f.Chat.LastAnswer == nil || f.Text != "hi" || f.Attachments[0].ID != "u" {
		t.Fatalf("fork %+v, %v", f, err)
	}
	if _, err := c.Fork("b", "c", "busy"); !IsBusy(err) {
		t.Errorf("busy: %v", err)
	}
	if _, err := c.MarkRead("b", "c", time.Time{}); err != nil || len(read) != 0 {
		t.Errorf("read now: body %v, %v", read, err)
	}
	if _, err := c.MarkRead("b", "c", time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)); err != nil || read["until"] != "2026-12-19T10:00:00Z" {
		t.Errorf("read until: body %v, %v", read, err)
	}
	if list, err := c.Unread(); err != nil || len(list) != 1 || list[0].BotName != "Ada" {
		t.Errorf("unread %+v, %v", list, err)
	}
}

func TestExportNameAndInlineImage(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/bots/b/chats/c/export", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("format") != "md" {
			w.WriteHeader(400)
			return
		}
		w.Header().Set("Content-Disposition", `attachment; filename="../../.ssh/My chat.md"`)
		io.WriteString(w, "# My chat\n")
	})
	mux.HandleFunc("GET /api/files", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("inline") != "image" {
			w.WriteHeader(400)
			return
		}
		switch r.URL.Query().Get("path") {
		case "a.png":
			w.Header().Set("Content-Type", "image/jpeg") // the content decides, not the name
			io.WriteString(w, "jpeg")
		case "page.html":
			w.Header().Set("Content-Type", "text/html")
			io.WriteString(w, "<script>")
		default:
			w.WriteHeader(415)
			io.WriteString(w, `{"error":"not a picture","code":"not_image"}`)
		}
	})
	c := level2Server(t, mux)
	name, data, err := c.Export("b", "c", true)
	if err != nil || name != "My chat.md" || string(data) != "# My chat\n" {
		t.Errorf("export %q %q %v", name, data, err)
	}
	if _, ext, err := c.InlineImage("a.png"); err != nil || ext != ".jpg" {
		t.Errorf("image: %q, %v", ext, err)
	}
	if _, _, err := c.InlineImage("page.html"); err == nil {
		t.Error("a page passed for a picture")
	}
	if _, _, err := c.InlineImage("x.svg"); err == nil || !strings.Contains(err.Error(), "not a picture") {
		t.Errorf("415: %v", err)
	}
}

func TestSafeFileName(t *testing.T) {
	for in, want := range map[string]string{"": "f", "..": "f", "/": "f", "a/b.md": "b.md", `c:\x\y.md`: "y.md", ".bashrc": "bashrc", "a\x1b[2Jb.md": "a[2Jb.md", "ok name.md": "ok name.md"} {
		if got := SafeFileName(in, "f"); got != want {
			t.Errorf("SafeFileName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestShareLinkAndEntries(t *testing.T) {
	if got := (&Share{Path: "/s/abc"}).Link("https://x.example/"); got != "https://x.example/s/abc" {
		t.Errorf("link %q", got)
	}
	if got := (&Share{Path: "/s/abc", URL: "https://pub.example/s/abc"}).Link("https://x.example"); got != "https://pub.example/s/abc" {
		t.Errorf("link %q", got)
	}
	for _, bad := range []string{"javascript:alert(1)", "https://x/ y", "\x1b]52;c;x\x07"} {
		if got := (&Share{URL: bad}).Link("https://x.example"); got != "" {
			t.Errorf("%q passed as %q", bad, got)
		}
	}
	msg := func(id, role string) sessions.Entry {
		return sessions.Entry{ID: id, Type: "message", Message: []byte(`{"role":"` + role + `"}`)}
	}
	entries := []sessions.Entry{msg("1", "user"), msg("2", "assistant"), msg("3", "toolResult"), msg("4", "assistant"),
		{ID: "c", Type: "compaction"}, msg("5", "user"), msg("6", "assistant")}
	if got := strings.Join(AnswerEntries(entries, ""), ","); got != "5,6" {
		t.Errorf("last answer: %s", got)
	}
	if got := strings.Join(AnswerEntries(entries, "1"), ","); got != "1,2,4" {
		t.Errorf("first answer: %s", got)
	}
	if AnswerEntries(entries, "nope") != nil || AnswerEntries(nil, "") != nil {
		t.Error("an unknown question gave entries")
	}
	if QuestionOf(entries, "4") != "1" || QuestionOf(entries, "5") != "5" || QuestionOf(entries, "x") != "" {
		t.Error("QuestionOf")
	}
}

func TestDeleteMessages(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/bots/b/chats/c/messages/delete", func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Entries []string }
		if json.NewDecoder(r.Body).Decode(&body) != nil || strings.Join(body.Entries, ",") != "id1,id2" {
			t.Error("wrong selection")
		}
		io.WriteString(w, `{"ok":true}`)
	})
	if err := level2Server(t, mux).DeleteMessages("b", "c", []string{"id1", "id2"}); err != nil {
		t.Fatal(err)
	}
}
