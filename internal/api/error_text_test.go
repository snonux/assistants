package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"unicode"

	"github.com/gorilla/websocket"

	"git.buetow.org/assistants/internal/bots"
	"git.buetow.org/assistants/internal/runner"
	"git.buetow.org/assistants/internal/sessions"
	"git.buetow.org/assistants/internal/themes"
)

// Handler-generated refusals are shown as they are. docs/API.md: the
// error text is a whole sentence, fit to show. Codes and statuses stay.
func TestHandlerErrorsAreSentences(t *testing.T) {
	e := newEnv(t)
	b := e.bot("Ada")
	var chat sessions.Info
	if code := e.do("POST", "/api/bots/"+b.ID+"/chats", nil, &chat); code != http.StatusCreated {
		t.Fatalf("create chat: %d", code)
	}

	cases := []struct {
		name, method, path, raw string
		body                    any
		origin                  string
		token                   bool
		status                  int
		code, error             string
	}{
		{"login origin", "POST", "/api/login", `{"token":"x"}`, nil, "https://evil.example", false, 403, "auth", "Login refused."},
		{"wrong password", "POST", "/api/login", `{"token":"nope"}`, nil, "", false, 401, "auth", "Wrong password, or too many wrong tries: wait a minute."},
		{"bad JSON", "POST", "/api/bots", `{`, nil, "", true, 400, "bad_request", "The JSON body could not be read."},
		{"empty chat name", "PATCH", "/api/bots/" + b.ID + "/chats/" + chat.ID, "", map[string]string{"name": "  "}, "", true, 400, "bad_request", "A chat needs a name."},
		{"export format", "GET", "/api/bots/" + b.ID + "/chats/" + chat.ID + "/export?format=pdf", "", nil, "", true, 400, "bad_request", "Use md or html as the export format."},
		{"fork without entry", "POST", "/api/bots/" + b.ID + "/chats/" + chat.ID + "/fork", "", map[string]string{}, "", true, 400, "bad_request", "Entry is the id of the message to branch at."},
		{"bad until", "POST", "/api/bots/" + b.ID + "/chats/" + chat.ID + "/read", `{`, nil, "", true, 400, "bad_request", "Until is a time like 2026-12-19T10:00:00Z."},
		{"upload without file", "POST", "/api/uploads", "", nil, "", true, 400, "bad_request", `Send the file as multipart field "file", at most 25 MB.`},
		{"bad resource", "PUT", "/api/skills/Nope", "", map[string]string{"content": "x"}, "", true, 400, "bad_request", "Bad name or empty content (names: a-z, 0-9, -)."},
		{"bad resource delete", "DELETE", "/api/skills/Nope", "", nil, "", true, 400, "bad_request", "Bad name."},
		{"bad path", "GET", "/api/files?path=../x", "", nil, "", true, 400, "bad_request", "Bad path."},
		{"not a picture", "GET", "/api/files?path=&inline=image", "", nil, "", true, 415, "not_image", "This file is not a picture that can be shown (PNG, JPEG, GIF or WebP up to 20 MB)."},
		{"bad memory name", "PUT", "/api/bots/" + b.ID + "/memory", "", map[string]string{"name": "../x.md", "content": "x"}, "", true, 400, "bad_request", `Bad memory file "../x.md".`},
		{"editor keys", "PUT", "/api/settings", "", map[string]string{"editor_keys": "emacs"}, "", true, 400, "bad_request", "Editor keys are standard, vi or helix."},
		{"theme", "PUT", "/api/settings", "", map[string]string{"theme": "neon"}, "", true, 400, "bad_request", "Theme is system or one of: " + strings.Join(themes.Names(), ", ") + "."},
		{"no vault", "GET", "/api/vault", "", nil, "", true, 404, "failed", "This server has no vault."},
		{"confirm answer", "POST", "/api/bots/" + b.ID + "/chats/" + chat.ID + "/confirmations/q1", "", map[string]string{"answer": "maybe"}, "", true, 400, "bad_request", `The answer is "yes" or "no".`},
		{"no browser", "POST", "/api/bots/" + b.ID + "/chats/" + chat.ID + "/confirmations/q1", "", map[string]string{"answer": "yes"}, "", true, 404, "failed", "This server has no browser."},
		{"theme light", "PUT", "/api/settings", "", map[string]string{"theme_light": "midnight"}, "", true, 400, "bad_request", "Theme_light is one of the light themes of: " + strings.Join(themes.Names(), ", ") + "."},
		{"theme dark", "PUT", "/api/settings", "", map[string]string{"theme_dark": "paper"}, "", true, 400, "bad_request", "Theme_dark is one of the dark themes of: " + strings.Join(themes.Names(), ", ") + "."},
	}
	for _, c := range cases {
		e.wantSentence(c.name, c.method, c.path, c.raw, c.body, c.origin, c.token, c.status, c.code, c.error)
	}
	e.wantStreamSentences(b.ID, chat.ID)
}

func (e *env) wantSentence(name, method, path, raw string, body any, origin string, token bool, status int, code, want string) {
	e.t.Helper()
	gotStatus, gotCode, msg := e.rawDo(method, path, raw, body, origin, token)
	if gotStatus != status || gotCode != code {
		e.t.Errorf("%s: %d %s, want %d %s (%q)", name, gotStatus, gotCode, status, code, msg)
	}
	if want != "" && msg != want {
		e.t.Errorf("%s: error %q, want %q", name, msg, want)
	}
	if !sentenceStyle(msg) {
		e.t.Errorf("%s: error %q is not a sentence", name, msg)
	}
}

func (e *env) wantStreamSentences(botID, chatID string) {
	e.t.Helper()
	st := e.stream(botID, chatID, "")
	st.until("the opening", func(r record) bool { return r.Type == "history" })
	for _, c := range []struct{ send, want string }{
		{`{"type":"nope"}`, "Unknown message type nope."},
		{`{"type":"prompt","text":""}`, "The message is empty."},
		{`{"type":"prompt","text":"/name"}`, "Usage: /name title."},
	} {
		if err := st.conn.WriteMessage(websocket.TextMessage, []byte(c.send)); err != nil {
			e.t.Fatal(err)
		}
		rec := st.until("the error", func(r record) bool { return r.Type == "error" })
		if rec.Code != "failed" || rec.Message != c.want || !sentenceStyle(rec.Message) {
			e.t.Errorf("stream %s: %+v, want failed %q", c.send, rec, c.want)
		}
	}
}

// Codes, mapped sentences, forwarded dependency text and a raw internal
// error stay as they are: only handler-generated wording changes.
func TestUserMessageKeepsMappedAndForwardedText(t *testing.T) {
	if got := userMessage(sessions.ErrNotFound); got != "Not found. It may have been deleted." {
		t.Errorf("not found: %q", got)
	}
	if got := userMessage(runner.ErrUnreachable); got != "The assistant could not be started. Try again in a moment." {
		t.Errorf("spawn: %q", got)
	}
	if got := userMessage(errors.New("connection closed")); got != "The assistant stopped before it answered." {
		t.Errorf("closed: %q", got)
	}
	if got := userMessage(errors.New("a bot needs a name of at most 60 characters")); got != "a bot needs a name of at most 60 characters" {
		t.Errorf("forwarded bots error rewritten: %q", got)
	}
	if got := userMessage(errors.New("open /tmp/x: permission denied")); got != "open /tmp/x: permission denied" {
		t.Errorf("internal error rewritten: %q", got)
	}
	if errorCode(bots.ErrNotFound, "failed") != "not_found" || errorCode(sessions.ErrNotFound, "failed") != "not_found" {
		t.Error("wire codes changed")
	}
}

func sentenceStyle(s string) bool {
	s = strings.TrimSpace(s)
	if s == "" {
		return false
	}
	r := []rune(s)
	if !unicode.IsUpper(r[0]) {
		return false
	}
	switch r[len(r)-1] {
	case '.', '!', '?':
		return true
	}
	return false
}

func (e *env) rawDo(method, path, raw string, body any, origin string, token bool) (int, string, string) {
	e.t.Helper()
	var rd io.Reader
	switch {
	case raw != "":
		rd = strings.NewReader(raw)
	case body != nil:
		data, _ := json.Marshal(body)
		rd = bytes.NewReader(data)
	}
	req, err := http.NewRequest(method, e.srv.URL+path, rd)
	if err != nil {
		e.t.Fatal(err)
	}
	if token {
		req.Header.Set("X-Assistants-Token", testToken)
	}
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	var out struct{ Error, Code string }
	_ = json.Unmarshal(data, &out)
	return resp.StatusCode, out.Code, out.Error
}
