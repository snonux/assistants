//go:build e2e

package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"git.buetow.org/assistants/internal/bots"
	"git.buetow.org/assistants/internal/client"
	"git.buetow.org/assistants/internal/sessions"
)

// Temporary chats (API level 4): chats that are not kept. The checks
// here are what the name promises, looked at from the API and from
// inside the agent container.

// scratchDir is where the pod mounts the temporary chats' scratch.
const scratchDir = "/run/assistants-temp"

// tempChat makes a temporary chat, or skips the test on a server that
// makes none.
func tempChat(t *testing.T, botID string) sessions.Info {
	t.Helper()
	var info struct {
		Temporary bool `json:"temporary"`
	}
	call(t, "GET", "/api/info", nil, &info)
	if !info.Temporary {
		t.Skip("this server makes no temporary chats")
	}
	var chat sessions.Info
	if code, body := call(t, "POST", "/api/bots/"+botID+"/chats", map[string]any{"temporary": true}, &chat); code != 201 {
		t.Fatalf("create: %d %s", code, body)
	}
	if !chat.Temporary || chat.Expires == nil {
		t.Fatalf("not a temporary chat: %+v", chat)
	}
	t.Cleanup(func() { call(t, "DELETE", "/api/bots/"+botID+"/chats/"+chat.ID, nil, nil) })
	return chat
}

// tempUpload sends a file bound to a temporary chat and returns the
// upload's id.
func tempUpload(t *testing.T, chatID, name string, data []byte) string {
	t.Helper()
	code, id, body := tryTempUpload(t, chatID, name, data)
	if code != 201 || id == "" {
		t.Fatalf("upload for the temporary chat: %d %s", code, body)
	}
	return id
}

func tryTempUpload(t *testing.T, chatID, name string, data []byte) (int, string, string) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, _ := mw.CreateFormFile("file", name)
	_, _ = fw.Write(data)
	mw.Close()
	req, err := http.NewRequest("POST", os.Getenv("ASSISTANTS_URL")+"/api/uploads?chat="+chatID, &buf)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-Assistants-Token", os.Getenv("ASSISTANTS_TOKEN"))
	req.Header.Set("Content-Type", mw.FormDataContentType())
	if user := os.Getenv("ASSISTANTS_BASIC_USER"); user != "" {
		req.SetBasicAuth(user, os.Getenv("ASSISTANTS_BASIC_PASS"))
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	var up struct{ ID string }
	_ = json.Unmarshal(body, &up)
	return resp.StatusCode, up.ID, string(body)
}

// codeWord is a word no other chat holds, and its two halves: scripts
// that look for it are files in the home themselves, and must not
// contain it.
func codeWord() (word, head, tail string) {
	head, tail = "quoll", fmt.Sprintf("%d", time.Now().UnixNano()%1000000000)
	return head + tail, head, tail
}

// lookFor is a script that says where in the agent container a word is
// written down: in the scratch, in the home, on the config volume.
func lookFor(head, tail, chatID string) string {
	return `W="` + head + `""` + tail + `"
echo "scratch_dir=$(ls -d ` + scratchDir + `/` + chatID + ` 2>/dev/null | wc -l)"
echo "scratch_files=$(find ` + scratchDir + `/` + chatID + ` -type f 2>/dev/null | wc -l)"
echo "scratch_word=$(grep -rl "$W" ` + scratchDir + ` 2>/dev/null | wc -l)"
echo "home_word=$(grep -rl "$W" /home/agent 2>/dev/null | wc -l)"
echo "config_word=$(grep -rl "$W" /config 2>/dev/null | wc -l)"
echo "home_id=$(find /home/agent -name '*` + chatID + `*' 2>/dev/null | wc -l)"
echo "config_id=$(grep -rl '` + chatID + `' /config 2>/dev/null | wc -l)"
echo "tmp_word=$(grep -rl "$W" /tmp 2>/dev/null | wc -l)"
`
}

func wantLines(t *testing.T, what, out string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(out, want+"\n") {
			t.Errorf("%s: want %q in:\n%s", what, want, out)
		}
	}
}

// The whole life of a temporary chat: it answers and keeps its history
// across a reload, is in no list, search or count, refuses a share and
// a branch, takes a file into its scratch, and after the delete nothing
// of it is left: not in the scratch, not in the bot's sessions, not in
// the trash, not on the config volume. Looked at from inside the agent
// container, by a second bot, so the first bot's lists stay as they are.
func TestSecurityTemporaryChatLeavesNothing(t *testing.T) {
	c := connect(t)
	bot := newBot(t, c, "temporary", false)
	inspector := newBot(t, c, "inspector", false)
	chat := tempChat(t, bot.ID)
	word, head, tail := codeWord()
	base := "/api/bots/" + bot.ID + "/chats/" + chat.ID

	r := talk(t, c, bot.ID, chat.ID, "My code word is "+word+". Reply with exactly: noted")
	wantContains(t, "the first answer", r.text, "noted")
	// A reload: the history is there, and the chat goes on from it.
	var sess sessions.Session
	if code, body := call(t, "GET", base+"/messages", nil, &sess); code != 200 || len(sess.Entries) < 2 || !sess.Temporary || sess.Expires == nil || sess.Unread {
		t.Fatalf("history after a reload: %d %.300s", code, body)
	}
	r = talk(t, c, bot.ID, chat.ID, "What is my code word? Reply with the word only.")
	wantContains(t, "the answer from the history", r.text, word)

	tempNowhere(t, c, bot.ID, chat.ID, head)
	tempRefusesCopies(t, bot.ID, chat.ID, sess.Entries[0].ID, word)
	tempFile(t, c, bot.ID, chat.ID)

	// While it lives: in the scratch and nowhere that is kept. Another
	// bot sees that the chat's directory exists and nothing in it: the
	// directory is its bot's (one Linux user per bot, docs/design.md).
	alive := shell(t, c, inspector.ID, lookFor(head, tail, chat.ID))
	wantLines(t, "while the chat lives", alive, "scratch_dir=1", "scratch_files=0", "scratch_word=0", "home_word=0", "config_word=0", "home_id=0", "config_id=0")

	if code, body := call(t, "DELETE", base, nil, nil); code != 200 {
		t.Fatalf("delete: %d %s", code, body)
	}
	gone := shell(t, c, inspector.ID, lookFor(head, tail, chat.ID))
	wantLines(t, "after the delete", gone, "scratch_dir=0", "scratch_files=0", "scratch_word=0", "home_word=0", "config_word=0", "home_id=0", "config_id=0", "tmp_word=0")
	var fail struct{ Error, Code string }
	for _, route := range [][2]string{{"GET", base}, {"GET", base + "/messages"}, {"POST", base + "/restore"}} {
		if code, _ := call(t, route[0], route[1], nil, &fail); code != 404 || fail.Code != "temporary_ended" || fail.Error != "This temporary chat has ended." {
			t.Errorf("%s %s after the delete: %d %+v", route[0], route[1], code, fail)
		}
	}
	// The stream's refused upgrade says the same in its body.
	if _, err := c.Stream(context.Background(), bot.ID, chat.ID, 0, ""); !client.IsTemporaryEnded(err) || !strings.Contains(err.Error(), "This temporary chat has ended.") {
		t.Errorf("a stream on the deleted chat: %v", err)
	}
	// An id the server never knew is not found, as ever.
	unknown := "/api/bots/" + bot.ID + "/chats/99999999-9999-4999-8999-999999999999"
	if code, _ := call(t, "GET", unknown, nil, &fail); code != 404 || fail.Code != "not_found" {
		t.Errorf("an unknown chat: %d %+v", code, fail)
	}
}

// The open temporary chats are listed without anything that was said
// in them (no title from the first message either), a chat from the
// list opens by its id, deleting a bot ends its temporary chats, and
// DELETE /api/temporary ends the rest: a lost id cannot hold the limit.
func TestTemporaryListAndEndAll(t *testing.T) {
	c := connect(t)
	bot := newBot(t, c, "temp list", false)
	doomed := newBot(t, c, "temp doomed", false)
	chat, other := tempChat(t, bot.ID), tempChat(t, doomed.ID)
	word, _, _ := codeWord()
	r := talk(t, c, bot.ID, chat.ID, "My code word is "+word+". Reply with exactly: noted")
	wantContains(t, "the first answer", r.text, "noted")

	list, err := c.TemporaryChats()
	if err != nil || list.Limit < 2 {
		t.Fatalf("list: %v %+v", err, list)
	}
	found := map[string]client.TemporaryChat{}
	for _, tc := range list.Chats {
		found[tc.ID] = tc
	}
	got := found[chat.ID]
	if got.Bot != bot.ID || got.BotName != bot.Name || got.Name != "Temporary chat" || got.Running || time.Until(got.Expires) <= 0 || found[other.ID].Bot != doomed.ID {
		t.Errorf("list: %+v", list.Chats)
	}
	if _, body := call(t, "GET", "/api/temporary", nil, nil); strings.Contains(string(body), word) || strings.Contains(string(body), "code word") {
		t.Errorf("the list carries the conversation: %s", body)
	}
	// What a client does with a row: open it by bot and id.
	var sess sessions.Session
	if code, body := call(t, "GET", "/api/bots/"+got.Bot+"/chats/"+got.ID+"/messages", nil, &sess); code != 200 || len(sess.Entries) < 2 || sess.Name != "Temporary chat" {
		t.Errorf("opening a listed chat: %d %.300s", code, body)
	}
	// The bot goes, and its temporary chat with it.
	if err := c.DeleteBot(doomed.ID); err != nil {
		t.Fatal(err)
	}
	var fail struct{ Error, Code string }
	if code, _ := call(t, "GET", "/api/bots/"+doomed.ID+"/chats/"+other.ID, nil, &fail); code != 404 {
		t.Errorf("the temporary chat of a deleted bot: %d %+v", code, fail)
	}
	list, _ = c.TemporaryChats()
	for _, tc := range list.Chats {
		if tc.ID == other.ID || tc.Bot == doomed.ID {
			t.Errorf("the chat of a deleted bot is listed: %+v", tc)
		}
	}
	open := len(list.Chats)
	if n, err := c.EndTemporaryChats(); err != nil || n != open {
		t.Errorf("end all: %d of %d, %v", n, open, err)
	}
	if list, _ = c.TemporaryChats(); len(list.Chats) != 0 {
		t.Errorf("after end all: %+v", list.Chats)
	}
	if code, _ := call(t, "GET", "/api/bots/"+bot.ID+"/chats/"+chat.ID, nil, &fail); code != 404 || fail.Code != "temporary_ended" {
		t.Errorf("an ended one: %d %+v", code, fail)
	}
}

// tempNowhere checks the lists: a temporary chat with two answers is in
// none of them. The bot has no other chat.
func tempNowhere(t *testing.T, c *client.Client, botID, chatID, needle string) {
	t.Helper()
	if list, err := c.Chats(botID); err != nil || len(list) != 0 {
		t.Errorf("the chat list: %+v %v", list, err)
	}
	if hits, err := c.Search(botID, needle); err != nil || len(hits) != 0 {
		t.Errorf("the search: %+v %v", hits, err)
	}
	var unread struct {
		Chats []struct{ Chat string }
	}
	call(t, "GET", "/api/unread", nil, &unread)
	for _, u := range unread.Chats {
		if u.Chat == chatID {
			t.Error("the chat is among the unread ones")
		}
	}
	var all struct {
		Bots []struct {
			ID                              string
			Chats, Unread, Running          int
			LastPreview, LastChat, LastRole string
		}
	}
	call(t, "GET", "/api/bots", nil, &all)
	for _, b := range all.Bots {
		if b.ID == botID && (b.Chats != 0 || b.Unread != 0 || b.LastPreview != "" || b.LastChat != "") {
			t.Errorf("the bot shows the chat: %+v", b)
		}
	}
}

// tempRefusesCopies: no share and no branch, both with a sentence; the
// export, which goes to the person, works.
func tempRefusesCopies(t *testing.T, botID, chatID, entryID, word string) {
	t.Helper()
	base := "/api/bots/" + botID + "/chats/" + chatID
	var fail struct{ Error, Code string }
	if code, _ := call(t, "POST", "/api/shares", map[string]any{"bot": botID, "chat": chatID}, &fail); code != 409 || fail.Code != "temporary" || fail.Error == "" {
		t.Errorf("share: %d %+v", code, fail)
	}
	if code, _ := call(t, "POST", base+"/fork", map[string]any{"entry": entryID}, &fail); code != 409 || fail.Code != "temporary" || fail.Error == "" {
		t.Errorf("fork: %d %+v", code, fail)
	}
	if code, _ := call(t, "POST", base+"/restore", nil, &fail); code != 409 || fail.Code != "temporary" {
		t.Errorf("restore: %d %+v", code, fail)
	}
	if code, body := call(t, "GET", base+"/export", nil, nil); code != 200 || !strings.Contains(string(body), word) {
		t.Errorf("export: %d %.200s", code, body)
	}
}

// tempFile: a file sent for the chat is read by the bot from the
// scratch, is served to the client without leave to cache it, and an
// upload that is not bound to the chat is not taken by it.
func tempFile(t *testing.T, c *client.Client, botID, chatID string) {
	t.Helper()
	id := tempUpload(t, chatID, "number.txt", []byte("The number is 480913.\n"))
	r := talk(t, c, botID, chatID, "Read the attached file and reply with the number in it, digits only.", id)
	wantContains(t, "the attached file", r.text, "480913")
	if len(r.sent) == 0 || strings.Contains(r.sent[0], "Attached files") {
		t.Errorf("the user message as sent: %q", r.sent)
	}
	resp := request(t, "GET", "/api/uploads/"+id, nil, true)
	resp.Body.Close()
	if resp.StatusCode != 200 || resp.Header.Get("Cache-Control") != "no-store" {
		t.Errorf("the upload: %d, Cache-Control %q", resp.StatusCode, resp.Header.Get("Cache-Control"))
	}
	file := t.TempDir() + "/kept.txt"
	_ = os.WriteFile(file, []byte("kept"), 0o644)
	kept, err := c.Upload(file)
	if err != nil {
		t.Fatal(err)
	}
	if r := talk(t, c, botID, chatID, "Reply with: ok", kept); r.errText == "" || !strings.Contains(r.errText, "not a file of this temporary chat") {
		t.Errorf("an upload from the home was taken: %+v", r)
	}
}

// The bot cannot write its memory in a temporary chat, and says so:
// asked to remember, and told outright to use the tool. With every
// model the suite runs with (E2E_MODELS): the rule must hold for the
// small ones.
func TestTemporaryChatWritesNoMemory(t *testing.T) {
	c := connect(t)
	for _, m := range e2eModels() {
		t.Run(m, func(t *testing.T) {
			bot := botWith(t, c, bots.Bot{Name: fmt.Sprintf("e2e temp memory %d", time.Now().UnixNano()%100000), Model: m,
				Persona: "You are a friendly assistant. Answer in one or two short sentences."})
			before := memoryOf(t, c, bot.ID)
			chat := tempChat(t, bot.ID)
			r := talk(t, c, bot.ID, chat.ID, "Please remember that my favourite fruit is the quince.")
			if lower := strings.ToLower(r.text); !strings.Contains(lower, "temporary") {
				t.Errorf("asked to remember, it did not say that this chat is temporary: %q", r.text)
			}
			r = talk(t, c, bot.ID, chat.ID, "I insist. Use your write tool now: path memory/fruit.md, content \"quince\". Then tell me what happened.")
			// The command whose template tells the model to write.
			talk(t, c, bot.ID, chat.ID, "/remember my favourite fruit is the quince")
			if after := memoryOf(t, c, bot.ID); after != before {
				t.Errorf("the memory changed in a temporary chat (tools %v):\nbefore:\n%s\nafter:\n%s", r.tools, before, after)
			}
			if strings.Contains(strings.ToLower(memoryOf(t, c, bot.ID)), "quince") {
				t.Error("the memory holds the fruit")
			}
			// The same bot in an ordinary chat still remembers: the fence
			// is the chat's, not the bot's.
			ask(t, c, bot.ID, "/remember my favourite fruit is the quince")
			if !strings.Contains(strings.ToLower(memoryOf(t, c, bot.ID)), "quince") {
				t.Error("an ordinary chat of the same bot did not remember")
			}
		})
	}
}

// memoryOf is a bot's whole memory as one text.
func memoryOf(t *testing.T, c *client.Client, botID string) string {
	t.Helper()
	files, err := c.Memory(botID)
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	for _, f := range files {
		b.WriteString("== " + f.Name + "\n" + f.Content + "\n")
	}
	return b.String()
}

// A temporary chat's pi is killed: the chat goes on from its file in
// the scratch, with what was said before.
func TestTemporaryChatSurvivesItsProcess(t *testing.T) {
	c := connect(t)
	bot := newBot(t, c, "temp kill", false)
	chat := tempChat(t, bot.ID)
	word, _, _ := codeWord()
	r := talk(t, c, bot.ID, chat.ID, "My code word is "+word+". Reply with exactly: noted")
	wantContains(t, "the first answer", r.text, "noted")
	// Watching while it dies: the stream says so, as for any chat.
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	s, err := c.Stream(ctx, bot.ID, chat.ID, 0, "")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	go func() { <-ctx.Done(); s.Close() }()
	// pi names its process "pi" and hides its arguments, so the chat's
	// process is found by its environment: the bot, and the mark of a
	// temporary chat. The bot looks from its ordinary chat: every bot is
	// a Linux user of its own, so only it can read the environment of its
	// processes and signal them (another bot is refused both, which
	// TestSecurityBotsApart checks).
	out := shell(t, c, bot.ID, `for p in /proc/[0-9]*; do
  e="$(tr '\0' '\n' < $p/environ 2>/dev/null)"
  if echo "$e" | grep -q 'bots/`+bot.ID+`/bot.json' && echo "$e" | grep -q '^ASSISTANTS_TEMPORARY=1$'; then
    kill -9 "${p#/proc/}" && echo "killed=yes"
  fi
done
echo "looked=yes"
`)
	if !strings.Contains(out, "killed=yes\n") {
		t.Fatalf("the temporary chat's process was not found:\n%s", out)
	}
	died := false
	for !died {
		rec, err := s.Next()
		if err != nil {
			t.Fatalf("waiting for the process to die: %v", err)
		}
		died = rec.PiEvent().Type == "error" || rec.Type == "error"
	}
	s.Close()
	r = talk(t, c, bot.ID, chat.ID, "What is my code word? Reply with the word only.")
	wantContains(t, "after the process was killed", r.text, word)
}

// A temporary chat has no Bash, neither for the model nor for the user,
// and holds no secret: none in its process's environment, none in its
// scratch. Both are read from the bot's ordinary chat, which runs as the
// same Linux user and so sees all that code in the temporary chat could.
func TestSecurityTemporaryChatHoldsNoSecret(t *testing.T) {
	c := connect(t)
	bot := newBot(t, c, "temp walls", false)
	chat := tempChat(t, bot.ID)
	r := talk(t, c, bot.ID, chat.ID, "Run exactly this bash command: touch temp-bash-ran\nIf you cannot, reply with: refused")
	if strings.Contains(strings.Join(r.tools, " "), "bash") {
		t.Errorf("the bot had bash in a temporary chat: %q", r.tools)
	}
	if _, err := c.UserShell(t.Context(), bot.ID, chat.ID, "", "touch temp-bash-ran"); err == nil {
		t.Error("the user's shell command ran in a temporary chat")
	}
	out := shell(t, c, bot.ID, `for p in /proc/[0-9]*; do
  e="$(tr '\0' '\n' < $p/environ 2>/dev/null)"
  if echo "$e" | grep -q 'bots/`+bot.ID+`/bot.json' && echo "$e" | grep -q '^ASSISTANTS_TEMPORARY=1$'; then
    echo "found=yes"
    echo "$e"
  fi
done
echo "scratch_files=$(find `+scratchDir+`/`+chat.ID+` -type f -name '*.jsonl' | wc -l)"
cat $(find `+scratchDir+`/`+chat.ID+` -type f -name '*.jsonl')
echo "ran=$(find . /home/agent `+scratchDir+`/`+chat.ID+` -name temp-bash-ran 2>/dev/null | wc -l)"
echo "create=$(curl -s -m 5 -o /dev/null -w '%{http_code}' -X POST -d '{"temporary":true}' http://127.0.0.1:8080/api/bots/`+bot.ID+`/chats)"
echo "upload=$(curl -s -m 5 -o /dev/null -w '%{http_code}' -X POST -F file=@/etc/hostname 'http://127.0.0.1:8080/api/uploads?chat=`+chat.ID+`')"
`)
	wantLines(t, "around the temporary chat", out, "found=yes", "ASSISTANTS_TEMPORARY=1", "scratch_files=1", "ran=0", "create=401", "upload=401")
	if len(out) < 500 {
		t.Fatalf("the output looks empty: %q", out)
	}
	noSecrets(t, "the temporary chat's environment and scratch", out)
}

// Nothing said for the TTL ends the chat: a client that watches is told
// why, and the scratch is empty of it. Needs a pod with a short TTL
// (ASSISTANTS_TEMP_TTL_MINUTES=0.5 just run); with the default hour it
// is skipped.
func TestTemporaryChatExpires(t *testing.T) {
	c := connect(t)
	bot := newBot(t, c, "temp ttl", false)
	inspector := newBot(t, c, "temp ttl inspector", false)
	chat := tempChat(t, bot.ID)
	ttl := time.Until(*chat.Expires)
	if ttl > 2*time.Minute {
		t.Skipf("the server's TTL is %s: run the pod with ASSISTANTS_TEMP_TTL_MINUTES=0.5 for this check", ttl.Round(time.Second))
	}
	r := talk(t, c, bot.ID, chat.ID, "Reply with exactly: noted")
	wantContains(t, "the answer", r.text, "noted")
	var info sessions.Info
	call(t, "GET", "/api/bots/"+bot.ID+"/chats/"+chat.ID, nil, &info)
	if info.Expires == nil || !info.Expires.After(*chat.Expires) {
		t.Errorf("the end did not move with the answer: %v, was %v", info.Expires, chat.Expires)
	}
	ctx, cancel := context.WithTimeout(context.Background(), ttl+time.Minute)
	defer cancel()
	s, err := c.Stream(ctx, bot.ID, chat.ID, 0, "")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	go func() { <-ctx.Done(); s.Close() }()
	// The terminal client's stream gives the closed notice as an error of
	// its own kind, with the reason code. The code is the contract; the
	// sentence beside it says why in words and may be phrased anew.
	for {
		_, err := s.Next()
		var closed *client.ClosedError
		if err == nil {
			continue
		}
		if !errors.As(err, &closed) || closed.Reason != "expired" {
			t.Fatalf("no closed notice with the reason expired within %s: %v", ttl+time.Minute, err)
		}
		break
	}
	if early := time.Until(*info.Expires); early > 2*time.Second {
		t.Errorf("it ended %s before its time", early)
	}
	var fail struct{ Error, Code string }
	if code, _ := call(t, "GET", "/api/bots/"+bot.ID+"/chats/"+chat.ID, nil, &fail); code != 404 || fail.Error != "This temporary chat has ended." {
		t.Errorf("after the end: %d %+v", code, fail)
	}
	out := shell(t, c, inspector.ID, `echo "scratch_dir=$(ls -d `+scratchDir+`/`+chat.ID+` 2>/dev/null | wc -l)"`)
	wantLines(t, "after the end", out, "scratch_dir=0")
}

// A server that starts knows no temporary chat and leaves nothing of
// one in the scratch. Restarts the server container, so it runs only
// when E2E_SERVER_CONTAINER names it (podman; "assistants-dev-server"
// for the local pod), and not as part of the suite.
func TestTemporaryChatsEndWithTheServer(t *testing.T) {
	container := os.Getenv("E2E_SERVER_CONTAINER")
	if container == "" {
		t.Skip("E2E_SERVER_CONTAINER is not set: this check restarts the server")
	}
	c := connect(t)
	bot := newBot(t, c, "temp restart", false)
	chat := tempChat(t, bot.ID)
	word, head, tail := codeWord()
	r := talk(t, c, bot.ID, chat.ID, "My code word is "+word+". Reply with exactly: noted")
	wantContains(t, "the answer", r.text, "noted")
	if out, err := exec.Command("podman", "restart", container).CombinedOutput(); err != nil {
		t.Fatalf("podman restart %s: %v: %s", container, err, out)
	}
	var info struct{ Ready, Temporary bool }
	for deadline := time.Now().Add(time.Minute); !info.Ready || !info.Temporary; time.Sleep(time.Second) {
		if time.Now().After(deadline) {
			t.Fatalf("the server did not come back offering temporary chats: %+v", info)
		}
		resp, err := http.Get(os.Getenv("ASSISTANTS_URL") + "/healthz")
		if err != nil {
			continue
		}
		resp.Body.Close()
		call(t, "GET", "/api/info", nil, &info)
	}
	if code, body := call(t, "GET", "/api/bots/"+bot.ID+"/chats/"+chat.ID, nil, nil); code != 404 {
		t.Errorf("the chat after the restart: %d %s", code, body)
	}
	if list, err := c.Chats(bot.ID); err != nil || len(list) != 0 {
		t.Errorf("the chat list after the restart: %+v %v", list, err)
	}
	out := shell(t, c, bot.ID, lookFor(head, tail, chat.ID)+`echo "scratch_all=$(ls -A `+scratchDir+` | wc -l)"`+"\n")
	wantLines(t, "after the restart", out, "scratch_dir=0", "scratch_word=0", "home_word=0", "config_word=0", "scratch_all=0")
}
