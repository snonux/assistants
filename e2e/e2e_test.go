//go:build e2e

// Package e2e checks a running assistants pod from the outside, through
// the same API client the terminal app uses. It talks to real models,
// so it is not part of `just test`:
//
//	just run && just e2e-local
//
// ASSISTANTS_URL and ASSISTANTS_TOKEN name the server. E2E_MODEL picks
// the model (a cheap one by default). E2E_LAN_IP, when set, is an
// address on the private network that the pod's NetworkPolicy must
// block; a plain podman pod has no such policy, so it is not set there.
package e2e

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"git.buetow.org/assistants/internal/bots"
	"git.buetow.org/assistants/internal/client"
	"git.buetow.org/assistants/internal/sessions"
)

func env(name, fallback string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return fallback
}

var model = env("E2E_MODEL", "ollama-cloud/gemma4:31b-cloud")

func connect(t *testing.T) *client.Client {
	t.Helper()
	url, token := os.Getenv("ASSISTANTS_URL"), os.Getenv("ASSISTANTS_TOKEN")
	if url == "" || token == "" {
		t.Skip("ASSISTANTS_URL and ASSISTANTS_TOKEN are not set")
	}
	c := client.New(url, token)
	c.BasicUser, c.BasicPass = os.Getenv("ASSISTANTS_BASIC_USER"), os.Getenv("ASSISTANTS_BASIC_PASS")
	return c
}

// newBot creates a bot for one test and trashes it afterwards.
func newBot(t *testing.T, c *client.Client, name string, web bool) *bots.Bot {
	t.Helper()
	b, err := c.CreateBot(bots.Bot{
		Name: fmt.Sprintf("e2e %s %d", name, time.Now().UnixNano()%100000), Model: model, Web: web,
		Persona: "You are a test assistant. Follow instructions exactly and answer in one short line.",
		Skills:  []string{"bots"},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.DeleteBot(b.ID) })
	return b
}

// run is the outcome of one prompt.
type run struct {
	text    string   // the assistant's text
	tools   []string // tools it called
	errText string   // an error event, if one came
	aborted bool
	sent    []string // the user messages as the stream gave them
}

// talk opens a stream on a chat, sends one prompt and waits for the run
// to settle.
func talk(t *testing.T, c *client.Client, botID, chatID, prompt string, attachments ...string) run {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	s, err := c.Stream(ctx, botID, chatID, 0, "")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	go func() { <-ctx.Done(); s.Close() }()
	return collect(t, s, func() {
		if _, err := s.Prompt(prompt, attachments); err != nil {
			t.Error(err)
		}
	})
}

// collect reads a stream until the run settles or dies. onOpen runs
// once the opening record has arrived.
func collect(t *testing.T, s *client.Stream, onOpen func()) run {
	t.Helper()
	var r run
	for {
		rec, err := s.Next()
		if err != nil {
			t.Fatalf("stream: %v (text so far: %q)", err, r.text)
		}
		switch rec.Type {
		case "history", "resumed":
			if onOpen != nil {
				onOpen()
			}
			continue
		case "error":
			r.errText = rec.Message
			return r
		}
		ev := rec.PiEvent()
		switch ev.Type {
		case "message_update":
			if ev.Delta.Type == "text_delta" {
				r.text += ev.Delta.Delta
			}
		case "tool_execution_start":
			r.tools = append(r.tools, ev.ToolName)
		case "message_end":
			if sessions.Role(ev.Message) == "user" {
				r.sent = append(r.sent, sessions.Text(ev.Message))
			}
		case "error":
			r.errText = ev.Error
			return r
		case "agent_settled":
			r.aborted = ev.Aborted
			return r
		}
	}
}

// ask starts a new chat with one prompt.
func ask(t *testing.T, c *client.Client, botID, prompt string, attachments ...string) (run, string) {
	t.Helper()
	chat, err := c.CreateChat(botID)
	if err != nil {
		t.Fatal(err)
	}
	return talk(t, c, botID, chat.ID, prompt, attachments...), chat.ID
}

func wantContains(t *testing.T, what, got, want string) {
	t.Helper()
	if !strings.Contains(strings.ToLower(got), strings.ToLower(want)) {
		t.Errorf("%s: %q does not contain %q", what, got, want)
	}
}

func TestChat(t *testing.T) {
	c := connect(t)
	bot := newBot(t, c, "chat", false)
	r, chatID := ask(t, c, bot.ID, "Reply with exactly the word: marzipan")
	wantContains(t, "answer", r.text, "marzipan")

	// The settled chat is in the list and its history comes from the
	// session file.
	chats, err := c.Chats(bot.ID)
	if err != nil || len(chats) != 1 || chats[0].ID != chatID || chats[0].Name == "" {
		t.Fatalf("chat list: %+v %v", chats, err)
	}
	sess, err := c.Messages(bot.ID, chatID)
	if err != nil || len(sess.Entries) < 2 {
		t.Fatalf("history: %+v %v", sess, err)
	}
	// The same chat continues with its context.
	r = talk(t, c, bot.ID, chatID, "Which word did I ask you to reply with? One word.")
	wantContains(t, "follow-up", r.text, "marzipan")
}

func TestMemoryAcrossChats(t *testing.T) {
	c := connect(t)
	bot := newBot(t, c, "memory", false)
	// A chat that is open before the fact is saved: the memory index is
	// read again before every run, so it must see the fact too.
	open, err := c.CreateChat(bot.ID)
	if err != nil {
		t.Fatal(err)
	}
	talk(t, c, bot.ID, open.ID, "Reply with: ready")

	r, _ := ask(t, c, bot.ID, "/remember the name of my boat is Kittiwake")
	if len(r.tools) == 0 {
		t.Errorf("/remember wrote nothing; answer: %q", r.text)
	}
	files, err := c.Memory(bot.ID)
	if err != nil {
		t.Fatal(err)
	}
	all := ""
	for _, f := range files {
		all += f.Content
	}
	wantContains(t, "memory files", all, "Kittiwake")

	r, _ = ask(t, c, bot.ID, "What is the name of my boat? One word.")
	wantContains(t, "recall in a new chat", r.text, "Kittiwake")
	r = talk(t, c, bot.ID, open.ID, "What is the name of my boat? One word.")
	wantContains(t, "recall in a chat that was already open", r.text, "Kittiwake")
}

func TestCrossBotRecall(t *testing.T) {
	c := connect(t)
	ada, bea := newBot(t, c, "ada", false), newBot(t, c, "bea", false)
	ask(t, c, ada.ID, "/remember my locker number is 4471")
	r, _ := ask(t, c, bea.ID, fmt.Sprintf("/bots %q what is my locker number?", ada.Name))
	wantContains(t, "answer from the other bot's memory", r.text, "4471")
}

func TestWebSearch(t *testing.T) {
	c := connect(t)
	bot := newBot(t, c, "web", true)
	r, _ := ask(t, c, bot.ID, "Use the web_search tool to find the capital of Bulgaria, then answer in one word.")
	if !strings.Contains(strings.Join(r.tools, " "), "web_search") {
		t.Errorf("web_search was not called: %v", r.tools)
	}
	wantContains(t, "answer", r.text, "Sofia")
}

func TestImage(t *testing.T) {
	c := connect(t)
	bot := newBot(t, c, "image", false)
	id, err := c.Upload("testdata/red.png")
	if err != nil {
		t.Fatal(err)
	}
	r, _ := ask(t, c, bot.ID, "What colour is this image? One word.", id)
	wantContains(t, "image description", r.text, "red")
}

// Two clients on one chat both get the stream.
func TestTwoClients(t *testing.T) {
	c := connect(t)
	bot := newBot(t, c, "two", false)
	chat, _ := c.CreateChat(bot.ID)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	watcher, err := c.Stream(ctx, bot.ID, chat.ID, 0, "")
	if err != nil {
		t.Fatal(err)
	}
	defer watcher.Close()
	seen := make(chan run, 1)
	go func() { seen <- collect(t, watcher, nil) }()
	time.Sleep(300 * time.Millisecond) // the watcher is subscribed
	r := talk(t, c, bot.ID, chat.ID, "Reply with exactly the word: nutmeg")
	wantContains(t, "the sender's stream", r.text, "nutmeg")
	select {
	case w := <-seen:
		wantContains(t, "the watcher's stream", w.text, "nutmeg")
	case <-ctx.Done():
		t.Fatal("the second client never saw the run settle")
	}
}

// A client that drops mid-run reconnects and gets the rest; the run
// went on without it.
func TestDisconnectAndResume(t *testing.T) {
	c := connect(t)
	bot := newBot(t, c, "resume", false)
	chat, err := c.CreateChat(bot.ID)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	s, err := c.Stream(ctx, bot.ID, chat.ID, 0, "")
	if err != nil {
		t.Fatal(err)
	}
	// Stream's context only bounds the handshake. Close each connection
	// on timeout so a blocked Next cannot stall the rest of the suite.
	context.AfterFunc(ctx, func() { s.Close() })
	if _, err := s.Next(); err != nil { // the opening
		t.Fatal(err)
	}
	if _, err := s.Prompt("Use the bash tool to run `sleep 8; echo tangerine-$((6*7))` and tell me its output. Do not calculate it yourself.", nil); err != nil {
		t.Fatal(err)
	}
	for { // until the tool runs
		rec, err := s.Next()
		if err != nil {
			t.Fatal(err)
		}
		ev := rec.PiEvent()
		if rec.Type == "error" || ev.Type == "error" || ev.Type == "agent_settled" {
			t.Fatalf("run ended before tool start (%s): %s %s", ev.Type, rec.Message, ev.Error)
		}
		if ev.Type == "tool_execution_start" {
			break
		}
	}
	since, epoch := s.Seq, s.Epoch
	s.Close()

	s2, err := c.Stream(ctx, bot.ID, chat.ID, since, epoch)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	context.AfterFunc(ctx, func() { s2.Close() })
	opening, err := s2.Next()
	if err != nil || opening.Type != "resumed" || !opening.Running {
		t.Fatalf("reconnect: %+v %v", opening, err)
	}
	r := collect(t, s2, nil)
	wantContains(t, "the rest of the run", r.text, "tangerine-42")

	// A fresh view during nothing: the whole chat from the file.
	sess, err := c.Messages(bot.ID, chat.ID)
	if err != nil || len(sess.Entries) < 4 {
		t.Fatalf("history after the run: %d entries, %v", len(sess.Entries), err)
	}
}

// pi killed mid-run: the client gets an error event, and the chat
// works again with the next prompt.
func TestKilledAssistantResumes(t *testing.T) {
	c := connect(t)
	bot := newBot(t, c, "kill", false)
	// The script kills its grandparent: bash check.sh <- bash -c <- pi.
	r, chatID := shellRun(t, c, bot.ID, `echo marker-saffron; kill -9 $(awk '{print $4}' /proc/$PPID/stat)`)
	if r.errText == "" {
		t.Fatalf("no error event after pi was killed; text: %q", r.text)
	}
	wantContains(t, "the error for the user", r.errText, "stopped unexpectedly")
	r = talk(t, c, bot.ID, chatID, "Reply with exactly the word: saffron")
	wantContains(t, "after the restart", r.text, "saffron")
}

// Stop ends the run and takes the queued message with it.
func TestStopClearsQueue(t *testing.T) {
	c := connect(t)
	bot := newBot(t, c, "stop", false)
	chat, _ := c.CreateChat(bot.ID)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	s, err := c.Stream(ctx, bot.ID, chat.ID, 0, "")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	go func() { <-ctx.Done(); s.Close() }()
	var acks []string
	cleared, settled := "", false
	for !settled {
		rec, err := s.Next()
		if err != nil {
			t.Fatalf("stream: %v (acks %v)", err, acks)
		}
		ev := rec.PiEvent()
		switch {
		case rec.Type == "history":
			_, _ = s.Prompt("Run the bash command `sleep 30` and then say: finished", nil)
		case rec.Type == "ack":
			acks = append(acks, rec.Disposition)
		case ev.Type == "tool_execution_start":
			_, _ = s.Prompt("And afterwards say: pineapple", nil)
			time.Sleep(time.Second) // let the second message reach the queue
			_ = s.Abort()
		case ev.Type == "queue_cleared":
			cleared = string(rec.Event)
		case ev.Type == "agent_settled":
			settled = true
		}
	}
	if len(acks) != 2 || acks[0] != "started" || acks[1] != "queued" {
		t.Errorf("acks: %v", acks)
	}
	wantContains(t, "the cleared queue", cleared, "pineapple")
	// Nothing runs on: the chat is idle and stays so.
	time.Sleep(3 * time.Second)
	chats, _ := c.ChatList(bot.ID)
	if len(chats) != 1 || chats[0].Running {
		t.Errorf("after stop: %+v", chats)
	}
}

// A deleted chat can be taken back.
func TestDeleteAndRestoreChat(t *testing.T) {
	c := connect(t)
	bot := newBot(t, c, "restore", false)
	_, chatID := ask(t, c, bot.ID, "Reply with exactly the word: quince")
	if err := c.DeleteChat(bot.ID, chatID); err != nil {
		t.Fatal(err)
	}
	if chats, _ := c.Chats(bot.ID); len(chats) != 0 {
		t.Fatalf("still listed after delete: %+v", chats)
	}
	if err := c.RestoreChat(bot.ID, chatID); err != nil {
		t.Fatal(err)
	}
	r := talk(t, c, bot.ID, chatID, "Which word did I ask you to reply with? One word.")
	wantContains(t, "the restored chat", r.text, "quince")
}

// A text-only model gets no image and says that it cannot see it,
// instead of describing a picture it never saw.
func TestImageToTextOnlyModel(t *testing.T) {
	c := connect(t)
	textOnly := ""
	models, _ := c.Models()
	for _, m := range models {
		if !m.Vision && m.Available && !m.Simulated {
			textOnly = m.ID
			break
		}
	}
	if textOnly == "" {
		t.Skip("no text-only model is available")
	}
	bot := newBot(t, c, "blind", false)
	if _, err := c.PatchBot(bot.ID, map[string]any{"model": textOnly}); err != nil {
		t.Fatal(err)
	}
	id, _ := c.Upload("testdata/red.png")
	r, chatID := ask(t, c, bot.ID, "What colour is this image? If you cannot see it, reply with exactly: I cannot see images.", id)
	wantContains(t, "the text-only model's answer ("+textOnly+")", r.text, "cannot see")
	// The history has the attachment as data and no image bytes.
	sess, err := c.Messages(bot.ID, chatID)
	if err != nil {
		t.Fatal(err)
	}
	first := string(sess.Entries[0].Message)
	if !strings.Contains(first, `"attachments"`) || strings.Contains(first, "Attached files") || len(first) > 2000 {
		t.Errorf("first entry: %.300s", first)
	}
}
