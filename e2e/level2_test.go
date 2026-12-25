//go:build e2e

package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"git.buetow.org/assistants/internal/client"
	"git.buetow.org/assistants/internal/sessions"
)

// call makes one API request as a client would, without the client
// package: these tests check the document's shapes, not the terminal
// client's reading of them. It returns the status and the body, and
// decodes the body into out when out is given.
func call(t *testing.T, method, path string, body, out any) (int, []byte) {
	t.Helper()
	resp := request(t, method, path, body, true)
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	if out != nil {
		if err := json.Unmarshal(data, out); err != nil {
			t.Fatalf("%s %s: %d %v in %.300q", method, path, resp.StatusCode, err, data)
		}
	}
	return resp.StatusCode, data
}

// request sends one request, with the password or without.
func request(t *testing.T, method, path string, body any, signedIn bool) *http.Response {
	t.Helper()
	var rd io.Reader
	if body != nil {
		data, _ := json.Marshal(body)
		rd = bytes.NewReader(data)
	}
	req, err := http.NewRequest(method, os.Getenv("ASSISTANTS_URL")+path, rd)
	if err != nil {
		t.Fatal(err)
	}
	if signedIn {
		req.Header.Set("X-Assistants-Token", os.Getenv("ASSISTANTS_TOKEN"))
	}
	if user := os.Getenv("ASSISTANTS_BASIC_USER"); user != "" {
		req.SetBasicAuth(user, os.Getenv("ASSISTANTS_BASIC_PASS"))
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

// fork is the answer of POST …/fork.
type fork struct {
	Chat        sessions.Info         `json:"chat"`
	Text        string                `json:"text"`
	Attachments []sessions.Attachment `json:"attachments"`
}

// userEntries are a chat's user messages, in order.
func userEntries(t *testing.T, c *client.Client, botID, chatID string) []sessions.Entry {
	t.Helper()
	sess, err := c.Messages(botID, chatID)
	if err != nil {
		t.Fatal(err)
	}
	var out []sessions.Entry
	for _, e := range sess.Entries {
		if e.Type == "message" && sessions.Role(e.Message) == "user" {
			out = append(out, e)
		}
	}
	return out
}

// entryIDs lists everything in a chat's history: what a fork must leave
// exactly as it was.
func entryIDs(t *testing.T, c *client.Client, botID, chatID string) string {
	t.Helper()
	sess, err := c.Messages(botID, chatID)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, e := range sess.Entries {
		ids = append(ids, e.ID)
	}
	return strings.Join(ids, " ")
}

// A chat with a first message, a photo and a prompt template, branched
// at each of them. The origin stays as it was; the branch holds the
// history before the message and answers when the message is sent anew.
func TestFork(t *testing.T) {
	c := connect(t)
	bot := newBot(t, c, "fork", false)
	photo, err := c.Upload("testdata/red.png")
	if err != nil {
		t.Fatal(err)
	}
	_, chat := ask(t, c, bot.ID, "The code word is walnut. Reply with: ok")
	talk(t, c, bot.ID, chat, "What colour is this image? One word.", photo)
	const typed = "/nutrition one small apple, answer in one line"
	live := talk(t, c, bot.ID, chat, typed, photo)
	users := userEntries(t, c, bot.ID, chat)
	if len(users) != 3 {
		t.Fatalf("user messages: %d", len(users))
	}
	// A prompt template is what was typed, in the stream and in the
	// history alike, with its photo as data.
	if len(live.sent) != 1 || live.sent[0] != typed {
		t.Errorf("the template message in the stream: %q", live.sent)
	}
	if got := sessions.Text(users[2].Message); got != typed || len(sessions.Attachments(users[2].Message)) != 1 {
		t.Errorf("the template message in the history: %q, %d files", got, len(sessions.Attachments(users[2].Message)))
	}
	before := entryIDs(t, c, bot.ID, chat)
	base := "/api/bots/" + bot.ID + "/chats/" + chat

	// At the photo: the text without the note, the photo as data.
	var atPhoto fork
	if code, body := call(t, "POST", base+"/fork", map[string]string{"entry": users[1].ID}, &atPhoto); code != 201 {
		t.Fatalf("fork at the photo: %d %s", code, body)
	}
	if atPhoto.Text != "What colour is this image? One word." || len(atPhoto.Attachments) != 1 ||
		atPhoto.Attachments[0].ID != photo || atPhoto.Attachments[0].Kind != "image" {
		t.Errorf("fork at the photo: %+v", atPhoto)
	}
	if atPhoto.Chat.ForkedFrom != chat || !strings.HasSuffix(atPhoto.Chat.Name, " (branch)") || atPhoto.Chat.Unread {
		t.Errorf("the branch's info: %+v", atPhoto.Chat)
	}
	if got := userEntries(t, c, bot.ID, atPhoto.Chat.ID); len(got) != 1 || got[0].ID != users[0].ID {
		t.Errorf("the branch's history: %d user messages", len(got))
	}
	// The branch goes on from there, with the old text and file.
	r := talk(t, c, bot.ID, atPhoto.Chat.ID, atPhoto.Text+" Then repeat the code word.", photo)
	wantContains(t, "the branch's answer", r.text, "red")
	wantContains(t, "the branch's memory of its history", r.text, "walnut")

	// At the template message: its text is the command, to send again.
	var atTemplate fork
	if code, body := call(t, "POST", base+"/fork", map[string]string{"entry": users[2].ID}, &atTemplate); code != 201 {
		t.Fatalf("fork at the template message: %d %s", code, body)
	}
	if atTemplate.Text != typed || len(atTemplate.Attachments) != 1 || atTemplate.Attachments[0].ID != photo {
		t.Errorf("fork at the template message: %+v", atTemplate)
	}
	if _, md, err := c.Export(bot.ID, chat, false); err != nil || !strings.Contains(string(md), typed) || strings.Contains(string(md), "Use the `nutrition` skill") {
		t.Errorf("the export of the template message: %v\n%s", err, md)
	}
	if got := userEntries(t, c, bot.ID, atTemplate.Chat.ID); len(got) != 2 || len(sessions.Attachments(got[1].Message)) != 1 {
		t.Errorf("the branch's history with the photo: %d user messages", len(got))
	}

	forkAtFirst(t, c, bot.ID, chat, users[0])
	for _, bad := range []struct {
		entry string
		code  int
	}{{"nosuchid", 404}, {answerID(t, c, bot.ID, chat), 400}} {
		if code, body := call(t, "POST", base+"/fork", map[string]string{"entry": bad.entry}, nil); code != bad.code {
			t.Errorf("fork at %q: %d %s, want %d", bad.entry, code, body, bad.code)
		}
	}
	if after := entryIDs(t, c, bot.ID, chat); after != before {
		t.Errorf("the forks changed their origin:\n%s\n%s", before, after)
	}
}

// forkAtFirst: there is no history to copy, so the branch is a chat
// that does not exist until its first message is sent.
func forkAtFirst(t *testing.T, c *client.Client, botID, chat string, first sessions.Entry) {
	t.Helper()
	var f fork
	if code, body := call(t, "POST", "/api/bots/"+botID+"/chats/"+chat+"/fork", map[string]string{"entry": first.ID}, &f); code != 201 {
		t.Fatalf("fork at the first message: %d %s", code, body)
	}
	if f.Text != "The code word is walnut. Reply with: ok" || f.Chat.ID == "" || f.Chat.ID == chat {
		t.Errorf("fork at the first message: %+v", f)
	}
	list, _ := c.Chats(botID)
	for _, in := range list {
		if in.ID == f.Chat.ID {
			t.Error("a branch at the first message is in the list before its first message")
		}
	}
	talk(t, c, botID, f.Chat.ID, "Reply with: fine")
	list, _ = c.Chats(botID)
	for _, in := range list {
		if in.ID == f.Chat.ID && strings.HasSuffix(in.Name, " (branch)") {
			treeOfFork(t, c, botID, chat, f.Chat.ID)
			return
		}
	}
	t.Errorf("the branch is not in the list under its name: %+v", list)
}

// treeOfFork: the branch stands below the chat it left, also one that
// was made at the first message, whose file does not say where it came from.
func treeOfFork(t *testing.T, c *client.Client, botID, chat, branch string) {
	t.Helper()
	for _, asked := range []string{chat, branch} {
		tree, err := c.Tree(botID, asked)
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, n := range tree {
			found = found || (n.ID == branch && n.Parent == chat && n.Depth == 1 && n.At == 1 && n.Question == "Reply with: fine")
		}
		if len(tree) < 2 || tree[0].ID != chat || !found {
			t.Errorf("the tree of %s: %+v", asked, tree)
		}
	}
}

// answerID is the id of an assistant message of the chat.
func answerID(t *testing.T, c *client.Client, botID, chatID string) string {
	t.Helper()
	sess, err := c.Messages(botID, chatID)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range sess.Entries {
		if sessions.Role(e.Message) == "assistant" {
			return e.ID
		}
	}
	t.Fatal("no answer in the chat")
	return ""
}

// A chat that was compacted is branched after the compaction: the
// branch has the summary and answers from it.
func TestForkAfterCompaction(t *testing.T) {
	c := connect(t)
	bot := newBot(t, c, "forkcompact", false)
	// pi compacts only what lies before the newest 20 000 tokens, so
	// the chat needs two long messages: the first is summarised, the
	// second is what is kept.
	filler := strings.Repeat("The quick brown fox jumps over the lazy dog. ", 2500)
	_, chat := ask(t, c, bot.ID, "The code word is hazelnut. Ignore the filler text that follows and reply with: ok\n\n"+filler)
	talk(t, c, bot.ID, chat, "Ignore this filler text too and reply with: still here\n\n"+filler)
	compact(t, c, bot.ID, chat)
	talk(t, c, bot.ID, chat, "Reply with: after")
	users := userEntries(t, c, bot.ID, chat)
	var f fork
	last := users[len(users)-1]
	if code, body := call(t, "POST", "/api/bots/"+bot.ID+"/chats/"+chat+"/fork", map[string]string{"entry": last.ID}, &f); code != 201 {
		t.Fatalf("fork after a compaction: %d %s", code, body)
	}
	sess, err := c.Messages(bot.ID, f.Chat.ID)
	if err != nil {
		t.Fatal(err)
	}
	compactions := 0
	for _, e := range sess.Entries {
		if e.Type == "compaction" {
			compactions++
		}
	}
	if compactions != 1 {
		t.Errorf("the branch has %d compactions, want 1", compactions)
	}
	r := talk(t, c, bot.ID, f.Chat.ID, "What is the code word? One word.")
	wantContains(t, "the branch's answer from the summary", r.text, "hazelnut")
}

// compact runs /compact, which the server does itself, and waits for
// the summary to be in the history.
func compact(t *testing.T, c *client.Client, botID, chatID string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	s, err := c.Stream(ctx, botID, chatID, 0, "")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.Next(); err != nil { // the opening
		t.Fatal(err)
	}
	if _, err := s.Prompt("/compact", nil); err != nil {
		t.Fatal(err)
	}
	// The ack comes when the compaction is done; an error says why not.
	for {
		rec, err := s.Next()
		if err != nil {
			t.Fatalf("/compact: %v", err)
		}
		if rec.Type == "error" {
			t.Fatalf("/compact: %s", rec.Message)
		}
		if rec.Type == "ack" {
			break
		}
	}
	sess, err := c.Messages(botID, chatID)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range sess.Entries {
		if e.Type == "compaction" {
			return
		}
	}
	t.Fatal("no compaction in the history")
}

// An answer makes its chat unread until a client says it showed it.
func TestUnread(t *testing.T) {
	c := connect(t)
	bot := newBot(t, c, "unread", false)
	_, chat := ask(t, c, bot.ID, "Reply with: pong")
	base := "/api/bots/" + bot.ID + "/chats/" + chat
	var info sessions.Info
	if code, body := call(t, "GET", base, nil, &info); code != 200 || !info.Unread || info.LastAnswer == nil {
		t.Fatalf("after an answer: %d %s", code, body)
	}
	var all struct {
		Chats []struct {
			Bot, Chat   string
			LastPreview string `json:"last_preview"`
		}
	}
	call(t, "GET", "/api/unread", nil, &all)
	found := false
	for _, u := range all.Chats {
		found = found || (u.Chat == chat && u.Bot == bot.ID && u.LastPreview != "")
	}
	if !found {
		t.Errorf("GET /api/unread lacks the chat: %+v", all.Chats)
	}
	var list struct {
		Bots []struct {
			ID     string
			Unread int
		}
	}
	call(t, "GET", "/api/bots", nil, &list)
	for _, b := range list.Bots {
		if b.ID == bot.ID && b.Unread != 1 {
			t.Errorf("the bot's unread count: %d", b.Unread)
		}
	}
	if code, body := call(t, "POST", base+"/read", map[string]any{"until": info.LastAnswer}, &info); code != 200 || info.Unread {
		t.Errorf("after reading: %d %s", code, body)
	}
	// The next answer makes it unread again.
	talk(t, c, bot.ID, chat, "Reply with: pong again")
	if call(t, "GET", base, nil, &info); !info.Unread {
		t.Error("a new answer did not make the chat unread")
	}
	if call(t, "POST", base+"/read", nil, &info); info.Unread {
		t.Error("reading without a time did not mark the chat read")
	}
}

func exportModelName(t *testing.T, c *client.Client, id string) string {
	t.Helper()
	models, err := c.Models()
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range models {
		if m.ID == id && m.Name != "" {
			return m.Name
		}
	}
	t.Fatalf("no display name for %s", id)
	return ""
}

// The chat as Markdown and HTML, and a picture of the home for display.
func TestExportAndInlineImage(t *testing.T) {
	c := connect(t)
	bot := newBot(t, c, "export", false)
	photo, err := c.Upload("testdata/red.png")
	if err != nil {
		t.Fatal(err)
	}
	_, chat := ask(t, c, bot.ID, "What colour is this image? One word.", photo)
	resp := request(t, "GET", "/api/bots/"+bot.ID+"/chats/"+chat+"/export?format=md", nil, true)
	md, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || !strings.Contains(resp.Header.Get("Content-Disposition"), ".md") {
		t.Fatalf("export: %d %v", resp.StatusCode, resp.Header)
	}
	for _, want := range []string{"# ", "## You", "What colour is this image? One word.", "[photo: red.png]", "## " + exportModelName(t, c, bot.Model)} {
		if !strings.Contains(string(md), want) {
			t.Errorf("the export lacks %q:\n%s", want, md)
		}
	}
	if strings.Contains(string(md), "Attached files") || strings.Contains(string(md), photo) {
		t.Errorf("the export holds the attachment note:\n%s", md)
	}
	base := "/api/bots/" + bot.ID + "/chats/" + chat + "/export?format="
	if code, html := call(t, "GET", base+"html", nil, nil); code != 200 || !bytes.HasPrefix(html, []byte("<!doctype html>")) || !bytes.Contains(html, []byte("What colour is this image?")) {
		t.Errorf("invalid HTML export or missing question (status %d)", code)
	}
	if code, _ := call(t, "GET", base+"unknown", nil, nil); code != 400 {
		t.Errorf("another format: %d", code)
	}

	resp = request(t, "GET", "/api/files?path=uploads/"+photo+"/red.png&inline=image", nil, true)
	resp.Body.Close()
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "image/png" || resp.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("a picture inline: %d %v", resp.StatusCode, resp.Header)
	}
	// The session file is no picture.
	if code, body := call(t, "GET", "/api/files?path=bots/"+bot.ID+"/MEMORY.md&inline=image", nil, nil); code != 415 && code != 404 {
		t.Errorf("a text file inline: %d %s", code, body)
	}
}

// A share is read without the password, holds the conversation and
// nothing else, and is gone when it is revoked.
func TestShare(t *testing.T) {
	c := connect(t)
	var srv struct{ Shares bool }
	call(t, "GET", "/api/info", nil, &srv)
	if !srv.Shares {
		t.Skip("shares are switched off on this server")
	}
	bot := newBot(t, c, "share", false)
	photo, err := c.Upload("testdata/red.png")
	if err != nil {
		t.Fatal(err)
	}
	_, chat := ask(t, c, bot.ID, "What colour is this image? One word.", photo)
	var info struct {
		ID, Path string
		Messages int
		Photos   bool
	}
	body := map[string]any{"bot": bot.ID, "chat": chat, "photos": true, "expires_days": 1}
	if code, data := call(t, "POST", "/api/shares", body, &info); code != 201 || info.Path != "/s/"+info.ID || !info.Photos || info.Messages != 2 {
		t.Fatalf("create: %d %s", code, data)
	}
	t.Cleanup(func() { call(t, "DELETE", "/api/shares/"+info.ID, nil, nil) })

	read := func(path string) (*http.Response, string) {
		resp := request(t, "GET", info.Path+path, nil, false)
		defer resp.Body.Close()
		data, _ := io.ReadAll(resp.Body)
		return resp, string(data)
	}
	resp, data := read("/data.json")
	if resp.StatusCode != 200 || resp.Header.Get("X-Robots-Tag") != "noindex, nofollow" || resp.Header.Get("Cache-Control") != "private, no-store" || len(resp.Cookies()) != 0 {
		t.Fatalf("the public data: %d %v", resp.StatusCode, resp.Header)
	}
	wantContains(t, "the public data", data, "What colour is this image? One word.")
	wantContains(t, "the public data", data, "red")
	for _, secret := range []string{bot.ID, chat, photo, "uploads", "Attached files", "red.png"} {
		if strings.Contains(data, secret) {
			t.Errorf("the public data holds %q: %s", secret, data)
		}
	}
	if resp, _ := read("/photo/0"); resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "image/png" {
		t.Errorf("the public photo: %d %s", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	if resp, _ := read(""); resp.StatusCode != 200 || !strings.Contains(resp.Header.Get("Content-Security-Policy"), "default-src 'none'") {
		t.Errorf("the public page: %d %v", resp.StatusCode, resp.Header)
	}
	// The link opens nothing but itself.
	other := request(t, "GET", "/api/bots", nil, false)
	other.Body.Close()
	if other.StatusCode != 401 {
		t.Errorf("the API without the password: %d", other.StatusCode)
	}
	if code, _ := call(t, "DELETE", "/api/shares/"+info.ID, nil, nil); code != 200 {
		t.Errorf("revoke: %d", code)
	}
	if resp, _ := read("/data.json"); resp.StatusCode != 404 {
		t.Errorf("after the revoke: %d", resp.StatusCode)
	}
}
