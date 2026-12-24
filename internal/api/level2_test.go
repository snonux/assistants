package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"git.buetow.org/assistants/internal/auth"
	"git.buetow.org/assistants/internal/sessions"
	"git.buetow.org/assistants/internal/shares"
)

// chatFile writes a session file: a question, an answer that uses a
// tool, and a second question with whatever text is given (a note of
// attachments, for example). The answers are stamped `answered`.
func (e *env) chatFile(botID, chatID, name, secondQuestion string, answered time.Time) {
	e.t.Helper()
	stamp := answered.UTC().Format(time.RFC3339Nano)
	second, _ := json.Marshal(secondQuestion)
	lines := []string{
		`{"type":"session","version":3,"id":"` + chatID + `","timestamp":"2026-12-18T10:00:00.000Z","cwd":"/home/agent/bots/` + botID + `"}`,
		`{"type":"message","id":"u1","parentId":null,"timestamp":"2026-12-18T10:00:01.000Z","message":{"role":"user","content":[{"type":"text","text":"Which boat?"}]}}`,
		`{"type":"session_info","id":"n1","parentId":"u1","timestamp":"2026-12-18T10:00:01.100Z","name":` + fmt.Sprintf("%q", name) + `}`,
		`{"type":"message","id":"a1","parentId":"n1","timestamp":"` + stamp + `","message":{"role":"assistant","provider":"ollama-cloud","model":"gemma4:31b-cloud","content":[{"type":"thinking","thinking":"SECRET-THOUGHT"},{"type":"text","text":"Let me look."},{"type":"toolCall","id":"c1","name":"bash","arguments":{"command":"cat SECRET-PATH"}}]}}`,
		`{"type":"message","id":"t1","parentId":"a1","timestamp":"` + stamp + `","message":{"role":"toolResult","toolCallId":"c1","toolName":"bash","content":[{"type":"text","text":"SECRET-OUTPUT\nline two"}]}}`,
		`{"type":"message","id":"a2","parentId":"t1","timestamp":"` + stamp + `","message":{"role":"assistant","provider":"ollama-cloud","model":"gemma4:31b-cloud","content":[{"type":"text","text":"A **ketch**."}]}}`,
		`{"type":"message","id":"u2","parentId":"a2","timestamp":"` + stamp + `","message":{"role":"user","content":[{"type":"text","text":` + string(second) + `}]}}`,
	}
	file := filepath.Join(e.home, sessions.Dir(botID), "2026-12-18T10-00-00-000Z_"+chatID+".jsonl")
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		e.t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		e.t.Fatal(err)
	}
}

// models gives the server a models.json, so answers have a model name.
func (e *env) models() {
	e.t.Helper()
	dir := filepath.Join(e.config, "pi")
	_ = os.MkdirAll(dir, 0o755)
	cfg := `{"providers":{"ollama-cloud":{"baseUrl":"http://127.0.0.1:8081/ollama/v1","models":[{"id":"gemma4:31b-cloud","name":"gemma4 31B","input":["text","image"]}]}}}`
	if err := os.WriteFile(filepath.Join(dir, "models.json"), []byte(cfg), 0o644); err != nil {
		e.t.Fatal(err)
	}
}

// get fetches a path, with the password or without, and returns the
// response with its body read.
func (e *env) get(path string, signedIn bool) (*http.Response, string) {
	e.t.Helper()
	req, _ := http.NewRequest("GET", e.srv.URL+path, nil)
	if signedIn {
		req.Header.Set("X-Assistants-Token", testToken)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp, string(body)
}

const (
	chatA = "aaaaaaaa-1111-4111-8111-111111111111"
	chatB = "bbbbbbbb-2222-4222-8222-222222222222"
)

func TestInfoLevel2(t *testing.T) {
	e := newEnv(t)
	var info struct {
		API        int
		Shares     *bool
		HTMLExport bool `json:"html_export"`
		Usage      map[string]any
		Limits     map[string]float64
	}
	e.do("GET", "/api/info", nil, &info)
	if info.API != 7 || info.Shares == nil || *info.Shares {
		t.Errorf("info: %+v", info)
	}
	if !info.HTMLExport {
		t.Error("info does not advertise html_export")
	}
	if _, ok := info.Usage["cost_usd"]; !ok {
		t.Errorf("usage has no cost_usd: %v", info.Usage)
	}
	if _, ok := info.Limits["cost_usd"]; !ok || info.Limits["requests"] != 100 {
		t.Errorf("limits: %v", info.Limits)
	}
}

// Chats answered before the marks were first written are read; a later
// answer is unread until a client says it showed it.
func TestUnreadMarks(t *testing.T) {
	e := newEnv(t)
	b := e.bot("Ada")
	e.chatFile(b.ID, chatA, "Old", "more?", time.Now().Add(-time.Hour))
	e.server.LoadReadMarks() // the server's start: the baseline
	time.Sleep(5 * time.Millisecond)
	answered := time.Now()
	e.chatFile(b.ID, chatB, "New", "more?", answered)

	var list struct {
		Chats []struct {
			ID         string
			Unread     bool
			LastAnswer *time.Time `json:"last_answer"`
		}
	}
	e.do("GET", "/api/bots/"+b.ID+"/chats", nil, &list)
	unread := map[string]bool{}
	for _, c := range list.Chats {
		unread[c.ID] = c.Unread
		if c.LastAnswer == nil {
			t.Errorf("chat %s has no last_answer", c.ID)
		}
	}
	if len(list.Chats) != 2 || unread[chatA] || !unread[chatB] {
		t.Fatalf("unread: %v", unread)
	}
	var botList struct {
		Bots []struct {
			Unread     int
			UnreadChat string `json:"unread_chat"`
		}
	}
	e.do("GET", "/api/bots", nil, &botList)
	if botList.Bots[0].Unread != 1 || botList.Bots[0].UnreadChat != chatB {
		t.Errorf("the bot's unread count: %+v", botList)
	}
	var all struct {
		Chats []map[string]any
	}
	e.do("GET", "/api/unread", nil, &all)
	if len(all.Chats) != 1 || all.Chats[0]["chat"] != chatB || all.Chats[0]["bot"] != b.ID || all.Chats[0]["bot_name"] != "Ada" ||
		all.Chats[0]["name"] != "New" || all.Chats[0]["last_preview"] != "more?" || all.Chats[0]["last_answer"] == nil {
		t.Errorf("GET /api/unread: %+v", all.Chats)
	}
	e.readMarks(b.ID, answered)
}

// readMarks is the second half of TestUnreadMarks: marking, and what
// becomes of a mark.
func (e *env) readMarks(botID string, answered time.Time) {
	t := e.t
	read := "/api/bots/" + botID + "/chats/" + chatB + "/read"
	var info struct {
		ID     string
		Unread bool
	}
	// Up to before the answer: still unread.
	if code := e.do("POST", read, map[string]any{"until": answered.Add(-time.Minute)}, &info); code != 200 || !info.Unread || info.ID != chatB {
		t.Errorf("read until before the answer: %d %+v", code, info)
	}
	if code := e.do("POST", read, map[string]any{"until": "yesterday"}, nil); code != 400 {
		t.Errorf("a bad until: %d", code)
	}
	if code := e.do("POST", "/api/bots/"+botID+"/chats/cccccccc-3333-4333-8333-333333333333/read", nil, nil); code != 404 {
		t.Errorf("an unknown chat: %d", code)
	}
	// Without a body: up to now.
	if code := e.do("POST", read, nil, &info); code != 200 || info.Unread {
		t.Errorf("read: %d %+v", code, info)
	}
	// A client that is behind does not take the mark back.
	e.do("POST", read, map[string]any{"until": answered.Add(-time.Minute)}, &info)
	if info.Unread {
		t.Error("an older mark made the chat unread again")
	}
	var all struct{ Chats []any }
	e.do("GET", "/api/unread", nil, &all)
	if len(all.Chats) != 0 {
		t.Errorf("unread after reading: %+v", all.Chats)
	}
	// The mark is on the config volume and holds across a restart.
	restarted := &Server{Config: e.config}
	if in := restarted.marked(sessions.Info{ID: chatB, LastAnswer: &answered}); in.Unread {
		t.Error("the mark did not survive a restart")
	}
	// Deleting the chat drops its mark.
	if code := e.do("DELETE", "/api/bots/"+botID+"/chats/"+chatB, nil, nil); code != 200 {
		t.Fatalf("delete: %d", code)
	}
	if data, _ := os.ReadFile(filepath.Join(e.config, "state", "read.json")); strings.Contains(string(data), chatB) || !strings.Contains(string(data), "baseline") {
		t.Errorf("the marks after the delete: %s", data)
	}
}

func TestForkOverTheAPI(t *testing.T) {
	e := newEnv(t)
	b := e.bot("Ada")
	e.chatFile(b.ID, chatA, "Boats", "more?", time.Now())
	fork := "/api/bots/" + b.ID + "/chats/" + chatA + "/fork"
	var errBody struct{ Code string }
	if code := e.do("POST", fork, map[string]string{"entry": "nope"}, &errBody); code != 404 || errBody.Code != "not_found" {
		t.Errorf("an unknown entry: %d %+v", code, errBody)
	}
	if code := e.do("POST", fork, map[string]string{"entry": "a2"}, &errBody); code != 400 || errBody.Code != "bad_request" {
		t.Errorf("an assistant message: %d %+v", code, errBody)
	}
	if code := e.do("POST", fork, map[string]string{}, nil); code != 400 {
		t.Errorf("no entry: %d", code)
	}
	// At the first message: a chat that is not in the list yet.
	var out struct {
		Chat        map[string]any
		Text        string
		Attachments []any
	}
	if code := e.do("POST", fork, map[string]string{"entry": "u1"}, &out); code != 201 {
		t.Fatalf("fork at the first message: %d", code)
	}
	if out.Text != "Which boat?" || out.Attachments == nil || len(out.Attachments) != 0 ||
		out.Chat["name"] != "Boats (branch)" || out.Chat["id"] == chatA || out.Chat["unread"] != false {
		t.Errorf("the branch: %+v", out)
	}
	var list struct{ Chats []any }
	e.do("GET", "/api/bots/"+b.ID+"/chats", nil, &list)
	if len(list.Chats) != 1 {
		t.Errorf("chats after a fork at the first message: %d", len(list.Chats))
	}
	if code := e.do("GET", "/api/bots/"+b.ID+"/chats/"+out.Chat["id"].(string)+"/messages", nil, nil); code != 200 {
		t.Errorf("the draft's history: %d", code)
	}
}

func TestExportMarkdown(t *testing.T) {
	e := newEnv(t)
	e.models()
	b := e.bot("Ada")
	up, err := e.server.Uploads.Save("boat.png", tinyPNG(t))
	if err != nil {
		t.Fatal(err)
	}
	question, _, _ := e.server.Uploads.Attach("And this one?", []string{up.ID}, true)
	e.chatFile(b.ID, chatA, `Boats: "ketch" / yawl?`, question, time.Now())
	base := "/api/bots/" + b.ID + "/chats/" + chatA + "/export"
	resp, md := e.get(base+"?format=md", true)
	if resp.StatusCode != 200 || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/markdown") ||
		resp.Header.Get("Content-Disposition") != `attachment; filename="boats-ketch-yawl.md"` {
		t.Errorf("export: %d %v", resp.StatusCode, resp.Header)
	}
	for _, want := range []string{"# Boats: \"ketch\" / yawl?\n", "18 December 2026 · Ada", "## You · 2026-12-18 10:00 UTC\n\nWhich boat?",
		"## gemma4 31B · ", "Let me look.", "A **ketch**.", "And this one?\n\n[photo: boat.png]"} {
		if !strings.Contains(md, want) {
			t.Errorf("the export lacks %q:\n%s", want, md)
		}
	}
	for _, not := range []string{"SECRET", "bash", "Attached files", up.ID} {
		if strings.Contains(md, not) {
			t.Errorf("the export holds %q:\n%s", not, md)
		}
	}
	_, withTools := e.get(base+"?format=md&tools=1", true)
	for _, want := range []string{"> **bash** `{\"command\":\"cat SECRET-PATH\"}`", "> bash → `SECRET-OUTPUT line two`"} {
		if !strings.Contains(withTools, want) {
			t.Errorf("the export with tools lacks %q:\n%s", want, withTools)
		}
	}
	if strings.Contains(withTools, "SECRET-THOUGHT") {
		t.Error("thinking is in the export")
	}
	if resp, _ := e.get(base+"?format=pdf", true); resp.StatusCode != 400 {
		t.Errorf("another format: %d", resp.StatusCode)
	}
	if resp, _ := e.get("/api/bots/"+b.ID+"/chats/"+chatB+"/export?format=md", true); resp.StatusCode != 404 {
		t.Errorf("an unknown chat: %d", resp.StatusCode)
	}
	if resp, _ := e.get(base+"?format=md", false); resp.StatusCode != 401 {
		t.Errorf("without the password: %d", resp.StatusCode)
	}
}

func TestExportName(t *testing.T) {
	for name, want := range map[string]string{
		"Boats": "boats", "": "chat", "../../etc/passwd": "etc-passwd", "ÄÖ \"x\"\r\n": "x", "---": "chat",
		strings.Repeat("long ", 40): strings.TrimSuffix(strings.Repeat("long-", 12), "-"),
	} {
		if got := exportName(name); got != want {
			t.Errorf("%q: %q, want %q", name, got, want)
		}
	}
}

func tinyPNG(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// A picture a bot made is served for display by what its bytes are;
// everything else in the home stays a download.
func TestFilesInlineImage(t *testing.T) {
	e := newEnv(t)
	write := func(name string, data []byte) {
		if err := os.WriteFile(filepath.Join(e.home, name), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("chart.png", tinyPNG(t))
	write("page.png", []byte("<html><script>alert(1)</script></html>"))
	write("drawing.svg", []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`))
	write("photo.txt", append([]byte("\xff\xd8\xff\xe0"), make([]byte, 64)...)) // a JPEG under another name
	_ = os.Mkdir(filepath.Join(e.home, "dir"), 0o755)
	if err := os.Truncate(filepath.Join(e.home, "page.png"), 64); err != nil {
		t.Fatal(err)
	}
	big := filepath.Join(e.home, "big.png")
	write("big.png", tinyPNG(t))
	if err := os.Truncate(big, maxInlineImage+1); err != nil {
		t.Fatal(err)
	}

	resp, body := e.get("/api/files?path=chart.png&inline=image", true)
	h := resp.Header
	if resp.StatusCode != 200 || h.Get("Content-Type") != "image/png" || h.Get("X-Content-Type-Options") != "nosniff" ||
		!strings.HasPrefix(h.Get("Cache-Control"), "private") || h.Get("Content-Disposition") != "inline" ||
		!strings.Contains(h.Get("Content-Security-Policy"), "sandbox") || body != string(tinyPNG(t)) {
		t.Errorf("a PNG inline: %d %v", resp.StatusCode, h)
	}
	if resp, _ := e.get("/api/files?path=photo.txt&inline=image", true); resp.Header.Get("Content-Type") != "image/jpeg" {
		t.Errorf("a JPEG by its content: %d %s", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	for _, path := range []string{"page.png", "drawing.svg", "big.png", "dir", ""} {
		resp, body := e.get("/api/files?path="+path+"&inline=image", true)
		if resp.StatusCode != http.StatusUnsupportedMediaType || !strings.Contains(body, `"code":"not_image"`) {
			t.Errorf("%q inline: %d %s", path, resp.StatusCode, body)
		}
	}
	if resp, _ := e.get("/api/files?path=chart.png&inline=1", true); resp.StatusCode != http.StatusUnsupportedMediaType {
		t.Errorf("inline=1: %d", resp.StatusCode)
	}
	if resp, _ := e.get("/api/files?path=../chart.png&inline=image", true); resp.StatusCode != 400 {
		t.Errorf("a path with ..: %d", resp.StatusCode)
	}
	if resp, _ := e.get("/api/files?path=nothing.png&inline=image", true); resp.StatusCode != 404 {
		t.Errorf("a missing file: %d", resp.StatusCode)
	}
	// Without inline it is a download, as before.
	if resp, _ := e.get("/api/files?path=chart.png", true); resp.Header.Get("Content-Type") != "application/octet-stream" {
		t.Errorf("a plain download: %s", resp.Header.Get("Content-Type"))
	}
}

// shareEnv is an env with shares on, a share page to serve, a chat and
// a photo in it.
func shareEnv(t *testing.T) (*env, string, string) {
	t.Helper()
	e := newEnv(t)
	e.models()
	store, err := shares.New(filepath.Join(e.config, "shares"))
	if err != nil {
		t.Fatal(err)
	}
	web := t.TempDir()
	_ = os.WriteFile(filepath.Join(web, "share.html"), []byte("<!doctype html><title>shared</title>"), 0o644)
	e.server.Shares, e.server.Web = store, os.DirFS(web)
	b := e.bot("Ada")
	up, err := e.server.Uploads.Save("boat.png", tinyPNG(t))
	if err != nil {
		t.Fatal(err)
	}
	question, _, _ := e.server.Uploads.Attach("And this one?", []string{up.ID}, true)
	e.chatFile(b.ID, chatA, "Boats", question, time.Now())
	return e, b.ID, up.ID
}

func TestShareIsPublicAndHoldsOnlyTheConversation(t *testing.T) {
	e, botID, uploadID := shareEnv(t)
	e.server.PublicURL = "https://chat.example.org/"
	var info struct {
		ID, Path, URL, Title, Bot, Chat string
		Messages                        int
		Photos                          bool
		Expires                         *time.Time
	}
	body := map[string]any{"bot": botID, "chat": chatA, "photos": true, "expires_days": 7}
	if code := e.do("POST", "/api/shares", body, &info); code != 201 {
		t.Fatalf("create: %d", code)
	}
	if !shares.ValidID(info.ID) || info.Path != "/s/"+info.ID || info.URL != "https://chat.example.org/s/"+info.ID ||
		info.Title != "Boats" || info.Bot != botID || info.Chat != chatA || info.Messages != 3 || !info.Photos ||
		info.Expires == nil || time.Until(*info.Expires) < 6*24*time.Hour {
		t.Errorf("info: %+v", info)
	}
	// The three public routes, without credentials.
	for path, kind := range map[string]string{"": "text/html", "/data.json": "application/json", "/photo/0": "image/png"} {
		resp, _ := e.get(info.Path+path, false)
		h := resp.Header
		if resp.StatusCode != 200 || !strings.HasPrefix(h.Get("Content-Type"), kind) {
			t.Errorf("%s: %d %s", path, resp.StatusCode, h.Get("Content-Type"))
		}
		if h.Get("X-Robots-Tag") != "noindex, nofollow" || h.Get("Referrer-Policy") != "no-referrer" ||
			h.Get("Cache-Control") != "private, no-store" || h.Get("X-Content-Type-Options") != "nosniff" ||
			h.Get("Content-Security-Policy") != sharePolicy || len(resp.Cookies()) != 0 {
			t.Errorf("%s: headers %v", path, h)
		}
	}
	_, data := e.get(info.Path+"/data.json", false)
	var public struct {
		Title, BotName string `json:"-"`
		Messages       []shares.Message
	}
	if err := json.Unmarshal([]byte(data), &public); err != nil {
		t.Fatal(err)
	}
	if len(public.Messages) != 3 || public.Messages[1].Model != "gemma4 31B" || public.Messages[1].Text != "Let me look.\n\nA **ketch**." ||
		public.Messages[2].Text != "And this one?" || len(public.Messages[2].Photos) != 1 {
		t.Errorf("the public messages: %s", data)
	}
	for _, secret := range []string{"SECRET", botID, chatA, uploadID, "uploads", "boat.png", "bash", `"bot"`, `"chat"`, `"id"`} {
		if strings.Contains(data, secret) {
			t.Errorf("the public data holds %q: %s", secret, data)
		}
	}
	if !strings.Contains(data, `"bot_name":"Ada"`) || !strings.Contains(data, `"title":"Boats"`) {
		t.Errorf("the public data: %s", data)
	}
	for _, path := range []string{"/photo/1", "/photo/x", "/photo/-1", "/other", "/data.json/x"} {
		if resp, _ := e.get(info.Path+path, false); resp.StatusCode != 404 {
			t.Errorf("%s: %d", path, resp.StatusCode)
		}
	}
	e.shareLifecycle(info.ID)
}

// shareLifecycle: the list, and the end of a share.
func (e *env) shareLifecycle(id string) {
	t := e.t
	var list struct{ Shares []struct{ ID string } }
	e.do("GET", "/api/shares", nil, &list)
	if len(list.Shares) != 1 || list.Shares[0].ID != id {
		t.Errorf("list: %+v", list)
	}
	if code := e.do("DELETE", "/api/shares/"+id, nil, nil); code != 200 {
		t.Errorf("revoke: %d", code)
	}
	for _, path := range []string{"", "/data.json", "/photo/0"} {
		resp, _ := e.get("/s/"+id+path, false)
		if resp.StatusCode != 404 || resp.Header.Get("X-Robots-Tag") == "" {
			t.Errorf("%s after the revoke: %d", path, resp.StatusCode)
		}
	}
	if code := e.do("DELETE", "/api/shares/"+id, nil, nil); code != 404 {
		t.Errorf("revoking twice: %d", code)
	}
	e.do("GET", "/api/shares", nil, &list)
	if len(list.Shares) != 0 {
		t.Errorf("list after the revoke: %+v", list)
	}
}

func TestShareSelectionAndRefusals(t *testing.T) {
	e, botID, _ := shareEnv(t)
	var info struct {
		ID, URL, Title string
		Messages       int
		Photos         bool
		Expires        *time.Time
	}
	body := map[string]any{"bot": botID, "chat": chatA, "entries": []string{"u2", "u1"}, "title": "  Two   questions "}
	if code := e.do("POST", "/api/shares", body, &info); code != 201 {
		t.Fatalf("create: %d", code)
	}
	if info.Messages != 2 || info.Photos || info.Title != "Two questions" || info.Expires != nil || info.URL != "" {
		t.Errorf("info: %+v", info)
	}
	_, data := e.get("/s/"+info.ID+"/data.json", false)
	if !strings.Contains(data, `"text":"And this one?\n\n[photo]"`) || strings.Contains(data, "ketch") {
		t.Errorf("a selection without photos: %s", data)
	}
	var errBody struct{ Code string }
	for _, bad := range []struct {
		body map[string]any
		code int
		word string
	}{
		{map[string]any{"bot": botID, "chat": chatA, "entries": []string{"nope"}}, 404, "not_found"},
		{map[string]any{"bot": botID, "chat": chatA, "entries": []string{"t1"}}, 400, "bad_request"},
		{map[string]any{"bot": botID, "chat": chatB}, 404, "not_found"},
		{map[string]any{"bot": "cccccccc-3333-4333-8333-333333333333", "chat": chatA}, 404, "not_found"},
		{map[string]any{"bot": botID, "chat": chatA, "expires_days": -1}, 400, "bad_request"},
	} {
		if code := e.do("POST", "/api/shares", bad.body, &errBody); code != bad.code || errBody.Code != bad.word {
			t.Errorf("%v: %d %s", bad.body, code, errBody.Code)
		}
	}
	// Too much text for one share.
	e.chatFile(botID, chatB, "Long", strings.Repeat("x", shares.MaxText+1), time.Now())
	if code := e.do("POST", "/api/shares", map[string]any{"bot": botID, "chat": chatB}, &errBody); code != 413 || errBody.Code != "too_large" {
		t.Errorf("too large: %d %s", code, errBody.Code)
	}
}

// The share routes are the only ones that opened: everything else
// still wants the password, whatever is appended to a share's path.
func TestNothingElseBecamePublic(t *testing.T) {
	e, botID, uploadID := shareEnv(t)
	var info struct{ ID string }
	e.do("POST", "/api/shares", map[string]any{"bot": botID, "chat": chatA, "photos": true}, &info)
	for _, path := range []string{
		"/api/shares", "/api/shares/" + info.ID, "/api/bots", "/api/unread", "/api/info", "/api/settings", "/api/models",
		"/api/bots/" + botID + "/chats", "/api/bots/" + botID + "/chats/" + chatA + "/messages",
		"/api/bots/" + botID + "/chats/" + chatA + "/export?format=md", "/api/uploads/" + uploadID,
		"/api/files?path=", "/api/files?path=uploads&inline=image",
	} {
		if resp, body := e.get(path, false); resp.StatusCode != 401 {
			t.Errorf("%s without the password: %d %.80s", path, resp.StatusCode, body)
		}
	}
	for _, method := range []string{"POST", "DELETE", "PUT"} {
		for _, path := range []string{"/api/shares", "/api/shares/" + info.ID, "/s/" + info.ID, "/s/" + info.ID + "/data.json"} {
			req, _ := http.NewRequest(method, e.srv.URL+path, strings.NewReader("{}"))
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			if resp.StatusCode < 400 {
				t.Errorf("%s %s without the password: %d", method, path, resp.StatusCode)
			}
		}
	}
	// An id is not a path: nothing outside the store is reached.
	for _, path := range []string{"/s/", "/s/..%2f..%2fapi%2fbots", "/s/" + info.ID + "%2f..%2f..%2fsettings", "/s/" + strings.ToUpper(info.ID),
		"/s/" + info.ID[:31], "/s/" + info.ID + "/photo/..%2f..%2f" + info.ID + ".json", "/s/" + info.ID + "/photo/0/..%2f..%2f..%2fsettings.json"} {
		if resp, body := e.get(path, false); resp.StatusCode != 404 {
			t.Errorf("%s: %d %.80s", path, resp.StatusCode, body)
		}
	}
	if _, err := os.Stat(filepath.Join(e.config, "shares", info.ID+".json")); err != nil {
		t.Errorf("the share is not on the config volume: %v", err)
	}
}

func TestSharesOffAndRateLimit(t *testing.T) {
	e, botID, _ := shareEnv(t)
	var info struct{ ID string }
	e.do("POST", "/api/shares", map[string]any{"bot": botID, "chat": chatA}, &info)

	// One source may ask only so often; the others are not affected
	// (here there is one: every test request comes from loopback).
	e.server.shareRate = auth.NewRate(3, time.Hour)
	for i := 0; i < 3; i++ {
		if resp, _ := e.get("/s/"+info.ID+"/data.json", false); resp.StatusCode != 200 {
			t.Fatalf("request %d: %d", i, resp.StatusCode)
		}
	}
	resp, _ := e.get("/s/"+info.ID+"/data.json", false)
	if resp.StatusCode != http.StatusTooManyRequests || resp.Header.Get("Retry-After") == "" || resp.Header.Get("X-Robots-Tag") == "" {
		t.Errorf("over the limit: %d %v", resp.StatusCode, resp.Header)
	}
	if resp, _ := e.get("/api/bots", true); resp.StatusCode != 200 {
		t.Errorf("the API is limited with the share routes: %d", resp.StatusCode)
	}

	// Switched off: no share is made or listed, and the link is gone.
	e.server.shareRate = auth.NewRate(100, time.Second)
	e.server.Shares = nil
	var errBody struct{ Code string }
	for _, call := range [][2]string{{"POST", "/api/shares"}, {"GET", "/api/shares"}, {"DELETE", "/api/shares/" + info.ID}} {
		if code := e.do(call[0], call[1], map[string]any{"bot": botID, "chat": chatA}, &errBody); code != 403 || errBody.Code != "shares_off" {
			t.Errorf("%s %s with shares off: %d %s", call[0], call[1], code, errBody.Code)
		}
	}
	for _, path := range []string{"", "/data.json"} {
		if resp, _ := e.get("/s/"+info.ID+path, false); resp.StatusCode != 404 {
			t.Errorf("%s with shares off: %d", path, resp.StatusCode)
		}
	}
	var srvInfo struct{ Shares bool }
	e.do("GET", "/api/info", nil, &srvInfo)
	if srvInfo.Shares {
		t.Error("info says shares are on")
	}
}
