package api

import (
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"git.buetow.org/assistants/internal/chats"
	"git.buetow.org/assistants/internal/sessions"
	"git.buetow.org/assistants/internal/shares"
	"git.buetow.org/assistants/internal/uploads"
)

// tempHome plays the runner for one temporary chat's directory.
type tempHome struct{ dirHome }

func (h tempHome) Remove() error { return os.RemoveAll(h.dir) }

// withTemp gives the server a scratch for temporary chats, in a
// directory, wired as the daemon wires the real one. off is the reason
// the server gives for making none ("" for none).
func (e *env) withTemp(off *string) string {
	e.t.Helper()
	scratch := e.t.TempDir()
	root, err := os.OpenRoot(scratch)
	if err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(func() { root.Close() })
	home := func(chatID string) uploads.ScratchHome { return tempHome{dirHome{filepath.Join(scratch, chatID)}} }
	files := uploads.NewScratch(root, home, "/run/assistants-temp")
	e.server.TempUploads = files
	e.server.Chats.Temp = &chats.Temp{
		Sessions: sessions.NewScratchStore(root),
		Attach:   func(chatID string) chats.Attach { return files.Attach(chatID) },
		Begin:    files.Begin,
		Remove:   func(chatID string) error { files.Forget(chatID); return home(chatID).Remove() },
		TTL:      time.Hour, Max: 2,
		Off: func() string { return *off },
	}
	return scratch
}

// tempSession puts a session file where the runner keeps a temporary
// chat's: what pi has written by the first answer.
func tempSession(t *testing.T, scratch, chatID string) {
	t.Helper()
	dir := filepath.Join(scratch, chatID, "session")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	lines := []string{
		`{"type":"session","version":3,"id":"` + chatID + `","timestamp":"2026-12-18T10:00:00.000Z"}`,
		`{"type":"message","id":"m1","parentId":null,"timestamp":"2026-12-18T10:00:01.000Z","message":{"role":"user","content":[{"type":"text","text":"A zanzibar question"}]}}`,
		`{"type":"message","id":"m2","parentId":"m1","timestamp":"2099-01-01T10:00:02.000Z","message":{"role":"assistant","content":[{"type":"text","text":"The zanzibar answer"}]}}`,
	}
	if err := os.WriteFile(filepath.Join(dir, "2026-12-18T10-00-00-000Z_"+chatID+".jsonl"), []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

// uploadTo posts one file, bound to a chat when chatID is given.
func (e *env) uploadTo(chatID, name string, data []byte) (int, uploads.Upload, string) {
	e.t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, _ := mw.CreateFormFile("file", name)
	_, _ = fw.Write(data)
	mw.Close()
	url := e.srv.URL + "/api/uploads"
	if chatID != "" {
		url += "?chat=" + chatID
	}
	req, _ := http.NewRequest("POST", url, &buf)
	req.Header.Set("X-Assistants-Token", testToken)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	var up uploads.Upload
	_ = json.Unmarshal(body, &up)
	return resp.StatusCode, up, string(body)
}

type apiError struct{ Error, Code string }

// A temporary chat answers like a chat to whoever has its id, and is
// nowhere else: not in the list, the search, the unread chats or the
// bot's preview and counts.
func TestTemporaryChatIsNowhereButUnderItsID(t *testing.T) {
	e := newEnv(t)
	off := ""
	scratch := e.withTemp(&off)
	b := e.bot("Ada")
	base := "/api/bots/" + b.ID + "/chats"
	var info struct {
		Temporary bool `json:"temporary"`
	}
	if e.do("GET", "/api/info", nil, &info); !info.Temporary {
		t.Error("info does not offer temporary chats")
	}
	var made sessions.Info
	if code := e.do("POST", base, map[string]any{"temporary": true}, &made); code != 201 || !made.Temporary || made.Expires == nil {
		t.Fatalf("create: %d %+v", code, made)
	}
	if left := time.Until(*made.Expires); left < 59*time.Minute || left > time.Hour {
		t.Errorf("expires in %s", left)
	}
	// As a draft it opens like any new chat, with nothing in it.
	var sess sessions.Session
	if code := e.do("GET", base+"/"+made.ID+"/messages", nil, &sess); code != 200 || !sess.Temporary || len(sess.Entries) != 0 {
		t.Fatalf("draft: %d %+v", code, sess)
	}
	tempSession(t, scratch, made.ID)
	if code := e.do("GET", base+"/"+made.ID+"/messages", nil, &sess); code != 200 || len(sess.Entries) != 2 || !sess.Temporary ||
		sess.Expires == nil || sess.Unread || sess.LastPreview != "The zanzibar answer" {
		t.Fatalf("history: %d %+v", code, sess.Info)
	}
	// "Read" is answered and keeps no mark: the mark is a line in a file.
	var read sessions.Info
	if code := e.do("POST", base+"/"+made.ID+"/read", nil, &read); code != 200 || read.Unread || !read.Temporary {
		t.Errorf("read: %d %+v", code, read)
	}
	if marks, _ := os.ReadFile(filepath.Join(e.config, "state", "read.json")); strings.Contains(string(marks), made.ID) {
		t.Errorf("a read mark was kept: %s", marks)
	}
	var list struct{ Chats []sessions.Info }
	if e.do("GET", base, nil, &list); len(list.Chats) != 0 {
		t.Errorf("listed: %+v", list.Chats)
	}
	var hits struct{ Hits []sessions.Hit }
	if e.do("GET", "/api/bots/"+b.ID+"/search?q=zanzibar", nil, &hits); len(hits.Hits) != 0 {
		t.Errorf("found by the search: %+v", hits.Hits)
	}
	var unread struct{ Chats []unreadChat }
	if e.do("GET", "/api/unread", nil, &unread); len(unread.Chats) != 0 {
		t.Errorf("unread: %+v", unread.Chats)
	}
	var all struct{ Bots []botInfo }
	e.do("GET", "/api/bots", nil, &all)
	if got := all.Bots[0]; got.Chats != 0 || got.Unread != 0 || got.LastPreview != "" || got.LastChat != "" || got.LastActive != nil {
		t.Errorf("the bot shows it: %+v", got)
	}
	// An ordinary chat is made as before, with a body or without.
	var plain sessions.Info
	if code := e.do("POST", base, map[string]any{"temporary": false}, &plain); code != 201 || plain.Temporary || plain.Expires != nil {
		t.Errorf("an ordinary chat: %d %+v", code, plain)
	}
	if code := e.do("POST", base, nil, &plain); code != 201 || plain.Temporary {
		t.Errorf("without a body: %d %+v", code, plain)
	}
}

// What would keep a copy is refused with a sentence; the export, which
// goes to the person, is not. Deleting ends the chat for good.
func TestTemporaryChatRefusesCopiesAndEnds(t *testing.T) {
	e := newEnv(t)
	off := ""
	scratch := e.withTemp(&off)
	b := e.bot("Ada")
	var made sessions.Info
	e.do("POST", "/api/bots/"+b.ID+"/chats", map[string]any{"temporary": true}, &made)
	tempSession(t, scratch, made.ID)
	base := "/api/bots/" + b.ID + "/chats/" + made.ID
	var fail apiError
	var err error
	if e.server.Shares, err = shares.New(filepath.Join(e.config, "shares")); err != nil {
		t.Fatal(err)
	}
	if code := e.do("POST", "/api/shares", map[string]any{"bot": b.ID, "chat": made.ID}, &fail); code != 409 || fail.Code != "temporary" || !strings.Contains(fail.Error, "cannot be shared") {
		t.Errorf("share: %d %+v", code, fail)
	}
	if code := e.do("POST", base+"/fork", map[string]any{"entry": "m1"}, &fail); code != 409 || fail.Code != "temporary" || !strings.Contains(fail.Error, "cannot be branched") {
		t.Errorf("fork: %d %+v", code, fail)
	}
	if code := e.do("POST", base+"/restore", nil, &fail); code != 409 || fail.Code != "temporary" {
		t.Errorf("restore while it lives: %d %+v", code, fail)
	}
	resp, text := e.get(base+"/export", true)
	if resp.StatusCode != 200 || !strings.Contains(text, "The zanzibar answer") {
		t.Errorf("export: %d %q", resp.StatusCode, text)
	}
	// A stream that is open when the chat is deleted is told so.
	s := e.stream(b.ID, made.ID, "")
	s.until("the opening", func(r record) bool { return r.Type == "history" })
	if code := e.do("DELETE", base, nil, nil); code != 200 {
		t.Fatalf("delete: %d", code)
	}
	closed := s.until("closed", func(r record) bool { return r.Type == "closed" })
	if closed.Reason != "deleted" || closed.Message != "This temporary chat has ended." {
		t.Errorf("closed: %+v", closed)
	}
	if _, err := os.Stat(filepath.Join(scratch, made.ID)); !os.IsNotExist(err) {
		t.Errorf("the scratch after the delete: %v", err)
	}
	for _, dir := range []string{"trash", filepath.Join("bots", b.ID, "sessions")} {
		if entries, _ := os.ReadDir(filepath.Join(e.home, dir)); len(entries) != 0 {
			t.Errorf("%s in the home: %v", dir, entries)
		}
	}
	// Gone for every route, by name and with a code of its own.
	routes := [][2]string{{"GET", base}, {"GET", base + "/messages"}, {"POST", base + "/restore"}, {"DELETE", base},
		{"GET", base + "/export"}, {"POST", base + "/read"}, {"GET", base + "/commands"}}
	for _, route := range routes {
		fail = apiError{}
		if code := e.do(route[0], route[1], nil, &fail); code != 404 || fail.Code != "temporary_ended" || fail.Error != "This temporary chat has ended." {
			t.Errorf("%s %s after the end: %d %+v", route[0], route[1], code, fail)
		}
	}
	for path, body := range map[string]map[string]any{base + "/fork": {"entry": "m1"}, "/api/shares": {"bot": b.ID, "chat": made.ID},
		base: {"name": "x"}} {
		method := "POST"
		if path == base {
			method = "PATCH"
		}
		fail = apiError{}
		if code := e.do(method, path, body, &fail); code != 404 || fail.Code != "temporary_ended" {
			t.Errorf("%s %s after the end: %d %+v", method, path, code, fail)
		}
	}
	// The stream's refused upgrade says it in its body.
	resp, text = e.get(base+"/stream", true)
	if resp.StatusCode != 404 || !strings.Contains(text, `"temporary_ended"`) || !strings.Contains(text, "This temporary chat has ended.") {
		t.Errorf("stream after the end: %d %q", resp.StatusCode, text)
	}
	// An id the server never knew is not found, as ever.
	unknown := "/api/bots/" + b.ID + "/chats/99999999-9999-4999-8999-999999999999"
	fail = apiError{}
	if code := e.do("GET", unknown, nil, &fail); code != 404 || fail.Code != "not_found" {
		t.Errorf("an unknown chat: %d %+v", code, fail)
	}
	resp, text = e.get(unknown+"/stream", true)
	if resp.StatusCode != 404 || !strings.Contains(text, `"not_found"`) {
		t.Errorf("stream of an unknown chat: %d %q", resp.StatusCode, text)
	}
}

// tempList is the answer of GET /api/temporary.
type tempList struct {
	Chats []tempItem
	Limit int
}

// The open temporary chats can be listed and ended together, so that
// one whose id a client lost does not hold the limit. The list carries
// nothing of what was said: a temporary chat is not titled after its
// first message.
func TestTemporaryListAndEndAll(t *testing.T) {
	e := newEnv(t)
	var list tempList
	if code := e.do("GET", "/api/temporary", nil, &list); code != 200 || list.Chats == nil || len(list.Chats) != 0 || list.Limit != 0 {
		t.Errorf("without a scratch: %d %+v", code, list)
	}
	off := ""
	scratch := e.withTemp(&off)
	ada, bob := e.bot("Ada"), e.bot("Bob")
	var first, second sessions.Info
	e.do("POST", "/api/bots/"+ada.ID+"/chats", map[string]any{"temporary": true}, &first)
	e.do("POST", "/api/bots/"+bob.ID+"/chats", map[string]any{"temporary": true}, &second)
	if first.Name != "Temporary chat" {
		t.Errorf("the name of a new one: %q", first.Name)
	}
	tempSession(t, scratch, first.ID) // a conversation, and no title made from it
	var info sessions.Info
	if e.do("GET", "/api/bots/"+ada.ID+"/chats/"+first.ID, nil, &info); info.Name != "Temporary chat" {
		t.Errorf("the name after the first answer: %q", info.Name)
	}
	if code := e.do("GET", "/api/temporary", nil, &list); code != 200 || len(list.Chats) != 2 || list.Limit != 2 {
		t.Fatalf("list: %d %+v", code, list)
	}
	got := list.Chats[0]
	if got.ID != first.ID || got.Bot != ada.ID || got.BotName != "Ada" || got.Name != "Temporary chat" || got.Running ||
		got.Created.IsZero() || time.Until(got.Expires) < 59*time.Minute || list.Chats[1].BotName != "Bob" {
		t.Errorf("list: %+v", list.Chats)
	}
	if _, text := e.get("/api/temporary", true); strings.Contains(text, "zanzibar") || strings.Contains(text, "preview") {
		t.Errorf("the list carries the conversation: %s", text)
	}
	if resp, _ := e.get("/api/temporary", false); resp.StatusCode != 401 {
		t.Errorf("without the password: %d", resp.StatusCode)
	}
	var fail apiError
	if code := e.do("POST", "/api/bots/"+ada.ID+"/chats", map[string]any{"temporary": true}, &fail); code != 429 || fail.Code != "temporary_limit" {
		t.Fatalf("a third of two: %d %+v", code, fail)
	}
	var ended struct{ Ended int }
	if code := e.do("DELETE", "/api/temporary", nil, &ended); code != 200 || ended.Ended != 2 {
		t.Errorf("end all: %d %+v", code, ended)
	}
	if e.do("GET", "/api/temporary", nil, &list); len(list.Chats) != 0 {
		t.Errorf("after end all: %+v", list.Chats)
	}
	if _, err := os.Stat(filepath.Join(scratch, first.ID)); !os.IsNotExist(err) {
		t.Errorf("the scratch after end all: %v", err)
	}
	if code := e.do("GET", "/api/bots/"+ada.ID+"/chats/"+first.ID, nil, &fail); code != 404 || fail.Code != "temporary_ended" {
		t.Errorf("an ended one: %d %+v", code, fail)
	}
	if code := e.do("POST", "/api/bots/"+ada.ID+"/chats", map[string]any{"temporary": true}, nil); code != 201 {
		t.Errorf("a new one after end all: %d", code)
	}
}

// Deleting a bot ends its temporary chats as a delete of each would:
// the stream is told, the scratch is removed, and the chat is in no
// list and holds no place of the limit.
func TestDeletingABotEndsItsTemporaryChats(t *testing.T) {
	e := newEnv(t)
	off := ""
	scratch := e.withTemp(&off)
	ada, bob := e.bot("Ada"), e.bot("Bob")
	var gone, stays sessions.Info
	e.do("POST", "/api/bots/"+ada.ID+"/chats", map[string]any{"temporary": true}, &gone)
	e.do("POST", "/api/bots/"+bob.ID+"/chats", map[string]any{"temporary": true}, &stays)
	tempSession(t, scratch, gone.ID)
	s := e.stream(ada.ID, gone.ID, "")
	s.until("the opening", func(r record) bool { return r.Type == "history" })
	if code := e.do("DELETE", "/api/bots/"+ada.ID, nil, nil); code != 200 {
		t.Fatalf("delete the bot: %d", code)
	}
	closed := s.until("closed", func(r record) bool { return r.Type == "closed" })
	if closed.Reason != "deleted" || closed.Message != "This temporary chat has ended." {
		t.Errorf("closed: %+v", closed)
	}
	if _, err := os.Stat(filepath.Join(scratch, gone.ID)); !os.IsNotExist(err) {
		t.Errorf("the scratch after the bot's delete: %v", err)
	}
	var list tempList
	if e.do("GET", "/api/temporary", nil, &list); len(list.Chats) != 1 || list.Chats[0].ID != stays.ID {
		t.Errorf("list after the bot's delete: %+v", list.Chats)
	}
	// The place is free again: Max is 2 here.
	if code := e.do("POST", "/api/bots/"+bob.ID+"/chats", map[string]any{"temporary": true}, nil); code != 201 {
		t.Errorf("a new one in the freed place: %d", code)
	}
}

// A file for a temporary chat goes to its scratch, is served while the
// chat lives (and not for a cache to keep), and is gone with it. The
// parameter is strict: no file lands in the home by mistake.
func TestTemporaryUploads(t *testing.T) {
	e := newEnv(t)
	off := ""
	scratch := e.withTemp(&off)
	b := e.bot("Ada")
	var made sessions.Info
	e.do("POST", "/api/bots/"+b.ID+"/chats", map[string]any{"temporary": true}, &made)
	code, up, body := e.uploadTo(made.ID, "notes.txt", []byte("for now only"))
	if code != 201 || up.ID == "" {
		t.Fatalf("upload: %d %s", code, body)
	}
	if data, _ := os.ReadFile(filepath.Join(scratch, made.ID, "uploads", up.ID, "notes.txt")); string(data) != "for now only" {
		t.Errorf("in the scratch: %q", data)
	}
	if _, err := os.Stat(filepath.Join(e.home, "uploads")); err == nil {
		t.Error("the upload reached the home")
	}
	resp, text := e.get("/api/uploads/"+up.ID, true)
	if resp.StatusCode != 200 || text != "for now only" || resp.Header.Get("Cache-Control") != "no-store" {
		t.Errorf("fetch: %d %q, Cache-Control %q", resp.StatusCode, text, resp.Header.Get("Cache-Control"))
	}
	// An ordinary upload is cached as before.
	_, kept, _ := e.uploadTo("", "kept.txt", []byte("kept"))
	if resp, _ := e.get("/api/uploads/"+kept.ID, true); !strings.Contains(resp.Header.Get("Cache-Control"), "immutable") {
		t.Errorf("an ordinary upload: Cache-Control %q", resp.Header.Get("Cache-Control"))
	}
	// Over the chat's room: refused, with a sentence.
	if code, _, body := e.uploadTo(made.ID, "half.bin", make([]byte, 13<<20)); code != 201 {
		t.Fatalf("half the room: %d %s", code, body)
	}
	if code, _, body := e.uploadTo(made.ID, "more.bin", make([]byte, 13<<20)); code != 413 || !strings.Contains(body, "too_large") {
		t.Errorf("over the cap: %d %s", code, body)
	}
	// Bound to a chat that is not a live temporary one: never the home.
	var plain sessions.Info
	e.do("POST", "/api/bots/"+b.ID+"/chats", nil, &plain)
	for _, id := range []string{plain.ID, "99999999-9999-4999-8999-999999999999", "../x"} {
		if code, _, body := e.uploadTo(id, "x.txt", []byte("x")); code != 404 {
			t.Errorf("upload for chat %q: %d %s", id, code, body)
		}
	}
	e.do("DELETE", "/api/bots/"+b.ID+"/chats/"+made.ID, nil, nil)
	if resp, _ := e.get("/api/uploads/"+up.ID, true); resp.StatusCode != 404 {
		t.Errorf("the file after the chat: %d", resp.StatusCode)
	}
	if code, _, body := e.uploadTo(made.ID, "late.txt", []byte("x")); code != 404 || !strings.Contains(body, "This temporary chat has ended.") {
		t.Errorf("an upload after the end: %d %s", code, body)
	}
	if entries, _ := os.ReadDir(filepath.Join(e.home, "uploads")); len(entries) != 1 {
		t.Errorf("the home's uploads: %v", entries)
	}
}

func TestTemporaryWorkspaceFilesFollowTheChat(t *testing.T) {
	e := newEnv(t)
	off := ""
	scratch := e.withTemp(&off)
	b := e.bot("Ada")
	base := "/api/bots/" + b.ID + "/chats"
	var chat sessions.Info
	if code := e.do("POST", base, map[string]any{"temporary": true}, &chat); code != 201 {
		t.Fatalf("creating temporary chat: %d", code)
	}
	dir := filepath.Join(scratch, chat.ID, "workspace")
	write := func() {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "note.txt"), []byte("only in scratch"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write()
	file := "/api/files?path=temporary/" + chat.ID + "/note.txt"
	resp, body := e.get(file, true)
	if resp.StatusCode != 200 || body != "only in scratch" || resp.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("workspace download: %d %q %q", resp.StatusCode, body, resp.Header.Get("Cache-Control"))
	}
	if resp, _ := e.get(file, false); resp.StatusCode != 401 {
		t.Errorf("anonymous workspace request: %d", resp.StatusCode)
	}
	if err := os.WriteFile(filepath.Join(dir, "picture.png"), []byte("\x89PNG\r\n\x1a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	picture := "/api/files?path=temporary/" + chat.ID + "/picture.png&inline=image"
	if resp, _ := e.get(picture, true); resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "image/png" || resp.Header.Get("Cache-Control") != "no-store" {
		t.Errorf("inline workspace picture: %d %v", resp.StatusCode, resp.Header)
	}
	if code := e.do("DELETE", base+"/"+chat.ID, nil, nil); code != 200 {
		t.Fatalf("deleting temporary chat: %d", code)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("workspace after delete: %v", err)
	}
	write() // A leftover file must not make an ended chat's workspace readable.
	if resp, _ := e.get(file, true); resp.StatusCode != 404 {
		t.Errorf("ended workspace request: %d", resp.StatusCode)
	}
	if resp, _ := e.get(picture, true); resp.StatusCode != 404 {
		t.Errorf("ended workspace picture: %d", resp.StatusCode)
	}
}

// The server says when it makes none and why, and how many it keeps.
func TestTemporaryOffAndLimit(t *testing.T) {
	e := newEnv(t)
	b := e.bot("Ada")
	base := "/api/bots/" + b.ID + "/chats"
	var info struct {
		Temporary *bool   `json:"temporary"`
		Reason    *string `json:"temporary_reason"`
	}
	var fail apiError
	// No scratch at all.
	if e.do("GET", "/api/info", nil, &info); info.Temporary == nil || *info.Temporary {
		t.Errorf("info without a scratch: %v", info.Temporary)
	}
	if code := e.do("POST", base, map[string]any{"temporary": true}, &fail); code != 403 || fail.Code != "temporary_off" || fail.Error == "" {
		t.Errorf("create without a scratch: %d %+v", code, fail)
	}
	off := "Temporary chats are off while the server records model requests for debugging (ASSISTANTS_DEBUG_REQUESTS)."
	e.withTemp(&off)
	if e.do("GET", "/api/info", nil, &info); *info.Temporary || info.Reason == nil || *info.Reason != off {
		t.Errorf("info while they are off: %v %v", *info.Temporary, info.Reason)
	}
	if code := e.do("POST", base, map[string]any{"temporary": true}, &fail); code != 403 || fail.Code != "temporary_off" || fail.Error != off {
		t.Errorf("create while off: %d %+v", code, fail)
	}
	off, info.Reason = "", nil
	if e.do("GET", "/api/info", nil, &info); !*info.Temporary || info.Reason != nil {
		t.Errorf("info does not offer them, or gives a reason: %v", info.Reason)
	}
	for i := 0; i < 2; i++ {
		if code := e.do("POST", base, map[string]any{"temporary": true}, nil); code != 201 {
			t.Fatalf("create %d: %d", i, code)
		}
	}
	if code := e.do("POST", base, map[string]any{"temporary": true}, &fail); code != 429 || fail.Code != "temporary_limit" || !strings.Contains(fail.Error, "already 2 temporary chats") {
		t.Errorf("a third of two: %d %+v", code, fail)
	}
	if code := e.do("POST", base, map[string]any{"temporary": "yes"}, &fail); code != 400 {
		t.Errorf("a body that is no JSON object of this kind: %d", code)
	}
	if code := e.do("POST", "/api/bots/99999999-9999-4999-8999-999999999999/chats", map[string]any{"temporary": true}, &fail); code != 404 {
		t.Errorf("for an unknown bot: %d", code)
	}
}
