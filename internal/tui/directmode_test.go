package tui

import (
	"context"
	"errors"
	"strings"
	"testing"

	"git.buetow.org/assistants/internal/bots"
	"git.buetow.org/assistants/internal/client"
	"git.buetow.org/assistants/internal/direct"
	"git.buetow.org/assistants/internal/sessions"
)

// importBackend is a server that takes turns (docs/API.md, "Completed
// exchanges").
type importBackend struct {
	*fakeBackend
	entries []sessions.Entry
	gone    bool
	fail    error
	got     []client.Exchange
}

func (b *importBackend) MessagesContext(context.Context, string, string) (*sessions.Session, error) {
	if b.gone {
		return nil, &client.Error{Status: 404, Code: "not_found"}
	}
	return &sessions.Session{Entries: b.entries}, nil
}

func (b *importBackend) Import(_ context.Context, _ string, x client.Exchange) (client.ImportReceipt, error) {
	if b.fail != nil {
		return client.ImportReceipt{}, b.fail
	}
	b.got = append(b.got, x)
	chat := x.Chat
	if chat == "" {
		chat = "imported"
	}
	return client.ImportReceipt{Chat: chat, Revision: x.ID}, nil
}

// model stands for OpenRouter.
type model struct {
	asked []direct.Request
	say   func(ctx context.Context, delta func(string)) error
}

func (o *model) complete(ctx context.Context, r direct.Request, delta func(string)) error {
	o.asked = append(o.asked, r)
	if o.say != nil {
		return o.say(ctx, delta)
	}
	delta("direct ")
	delta("answer " + itoa(len(o.asked)))
	return nil
}

func directDriver(t *testing.T) (*driver, *importBackend, *model) {
	t.Helper()
	d := newDriver(t, 110)
	be := &importBackend{fakeBackend: d.be, entries: []sessions.Entry{
		{ID: "e1", Type: "message", Message: []byte(`{"role":"user","content":"hello there"}`)},
		{ID: "e2", Type: "message", Message: []byte(`{"role":"assistant","content":[{"type":"text","text":"Hi! How can I help?"}]}`)},
	}}
	be.info = &client.Info{ChatImport: true}
	for i := range be.bots {
		be.bots[i].Web = true
	}
	o := &model{}
	d.m.be = be
	d.m.opts.Direct = &DirectOptions{Auto: true, Model: "google/gemma", Key: func() (string, error) { return "key", nil },
		Store: &direct.Store{Dir: t.TempDir()}, Complete: o.complete}
	return d, be, o
}

// lose fails the connection n times.
func (d *driver) lose(n int) {
	for range n {
		_, _ = d.m.Update(openedMsg{gen: d.m.gen, err: errors.New("no route to host")})
	}
}

func (d *driver) say(text string) {
	d.typeText(text)
	d.key("enter")
}

func (d *driver) serverBack() { d.send(directProbed{session: d.m.direct.session, ok: true}) }

func (d *driver) enableDrafts() {
	drafts := map[string]string{}
	d.m.opts.LoadDraft = func(key string) string { return drafts[key] }
	d.m.opts.SaveDraft = func(key, text string) { drafts[key] = text }
}

func TestLeaveChatDuringDirectAnswer(t *testing.T) {
	for _, answer := range []string{"partial answer", "  "} {
		t.Run(answer, func(t *testing.T) { leaveDuringDirectAnswer(t, answer) })
	}
}

func leaveDuringDirectAnswer(t *testing.T, answer string) {
	d, be, o := directDriver(t)
	d.enableDrafts()
	d.open()
	d.key("f6")
	o.say = func(ctx context.Context, delta func(string)) error {
		delta(answer)
		<-ctx.Done()
		return ctx.Err()
	}
	d.m.setComposer("first")
	d.m.Update(keyMsg("enter"))
	pieces := d.m.direct.pieces
	d.m.Update(<-pieces)
	d.m.setComposer("second")
	d.key("enter")
	d.key("ctrl+n")
	d.send(<-pieces) // the old request finishes in the new chat
	if got := d.m.ta.Value(); got != "" {
		t.Errorf("new chat inherited %q", got)
	}
	d.open()
	if got := d.m.ta.Value(); got != "first\nsecond" {
		t.Errorf("returned to draft %q, want both questions", got)
	}
	if strings.TrimSpace(answer) == "" {
		if len(be.got) != 0 {
			t.Errorf("imported an empty answer: %+v", be.got)
		}
	} else if len(be.got) != 1 || be.got[0].Prompt != "first" || be.got[0].Answer != answer {
		t.Errorf("imported turns %+v", be.got)
	}
	if len(o.asked) != 1 || be.conn.promptCount() != 0 {
		t.Error("returning to the chat asked again")
	}
}

func TestLeaveChatWhileReconnecting(t *testing.T) {
	d := newDriver(t, 110)
	d.enableDrafts()
	d.open()
	d.m.setComposer("may have arrived")
	d.key("enter")
	if d.be.conn.promptCount() != 1 {
		t.Fatal("expected a send before losing the connection")
	}
	d.lose(1)
	d.m.setComposer("unsent")
	d.key("enter")
	d.m.atts = []*attachment{{id: "a1", name: "notes", state: attReady}}
	d.m.setComposer("with file")
	d.key("enter")
	d.m.setComposer("still typing")
	d.key("ctrl+n")
	if got := d.m.ta.Value(); got != "" || len(d.m.atts) != 0 {
		t.Errorf("new chat inherited %q with %d files", got, len(d.m.atts))
	}
	d.open()
	if got := d.m.ta.Value(); got != "still typing\nunsent\nwith file" {
		t.Errorf("returned to draft %q, want existing text and only unsent messages", got)
	}
	if n := d.be.conn.promptCount(); n != 0 {
		t.Errorf("sent %d prompts on return", n)
	}
	if len(d.m.atts) != 1 || d.m.atts[0].id != "a1" {
		t.Errorf("missing attachment on return: %v", d.m.atts)
	}
}

func TestLeaveNewChatBeforeCreation(t *testing.T) {
	d := newDriver(t, 110)
	d.enableDrafts()
	d.open()
	d.key("ctrl+n")
	d.m.atts = []*attachment{{id: "a1", name: "notes", state: attReady}}
	d.m.setComposer("read this")
	_, create := d.m.Update(keyMsg("enter"))

	// A file attached after submission can still travel to another chat.
	portable := &attachment{id: "a2", name: "other", state: attReady}
	d.m.atts = append(d.m.atts, portable)
	d.open()
	d.run(create) // the reply arrives after switching back to c1
	if d.be.created != 1 || d.m.chatID != "c1" || d.m.ta.Value() != "" {
		t.Errorf("after %d creations, in chat %q with text %q", d.be.created, d.m.chatID, d.m.ta.Value())
	}
	if len(d.m.atts) != 1 || d.m.atts[0] != portable {
		t.Errorf("existing chat inherited %d files, want only the hand-added file", len(d.m.atts))
	}
	d.run(d.m.openChat("b2", ""))
	if d.m.ta.Value() != "" || len(d.m.atts) != 1 || d.m.atts[0] != portable {
		t.Errorf("other bot inherited %q with %d files", d.m.ta.Value(), len(d.m.atts))
	}
	d.run(d.m.openChat("b1", ""))
	if d.m.ta.Value() != "read this" || len(d.m.atts) != 2 || d.m.atts[1].id != "a1" {
		t.Errorf("returned to draft %q with files %v", d.m.ta.Value(), d.m.atts)
	}
}

func TestLeaveChatWhileTypingShellCommand(t *testing.T) {
	d := newDriver(t, 110)
	d.enableDrafts()
	d.open()
	d.lose(1)
	d.m.setComposer("unsent")
	d.key("enter")
	d.m.setComposer("!ls")
	d.key("ctrl+n")
	d.open()
	if got := d.m.ta.Value(); got != "unsent" {
		t.Errorf("returned to draft %q, want the question without the shell command", got)
	}
}

func TestDirectModeTakesTheChatOver(t *testing.T) {
	d, be, o := directDriver(t)
	d.open()
	d.lose(directAfter)
	d.wantView("Reconnecting…")
	d.wantNotView("── Direct mode")
	d.lose(1)
	d.wantView("── Direct mode ──", "The server does not answer.", "google/gemma", directMark+" · Ada", "Hi! How can I help?")
	d.wantNotView("Reconnecting…")

	d.say("go on")
	d.wantView("› go on", "direct answer 1")
	if r := o.asked[0]; r.Key != "key" || !r.Web || len(r.History) != 1 || r.History[0].Answer != "Hi! How can I help?" || r.Prompt != "go on" {
		t.Errorf("request %+v", r)
	}
	d.say("and on")
	if n := len(o.asked[1].History); n != 2 {
		t.Errorf("the second question came with %d turns", n)
	}

	opens := len(be.opens)
	d.serverBack()
	if len(be.got) != 2 || be.got[0].Chat != "c1" || be.got[0].Base != "e2" || be.got[0].Resolution != "" {
		t.Fatalf("imported %+v", be.got)
	}
	d.wantView("Back on the server.")
	d.wantNotView("── Direct mode", directMark+" ·")
	if len(be.opens) != opens+1 || be.opens[opens].since != 0 || d.m.chatID != "c1" {
		t.Errorf("the chat is not followed again: %+v", be.opens)
	}
	if len(d.m.opts.Direct.Store.Pending()) != 0 {
		t.Error("imported turns are still pending")
	}
	// The server's history has the turns: nothing on screen is doubled,
	// and nothing is sent to it a second time.
	d.feed(`{"type":"history","seq":0,"epoch":"e2","running":false,"entries":[
		{"id":"x","type":"message","message":{"role":"user","content":"go on"}},
		{"id":"y","type":"message","message":{"role":"assistant","content":"direct answer 1"}}]}`)
	if strings.Count(d.view(), "› go on") != 1 || len(be.conn.prompts) != 0 {
		t.Errorf("prompts %+v\n%s", be.conn.prompts, d.view())
	}
}

// A message that reached the server may be answered there: it waits. One
// typed while nobody was connected is answered at once.
func TestDirectModeAndUnsentMessages(t *testing.T) {
	d, _, o := directDriver(t)
	d.open()
	d.say("sent before")
	d.lose(1)
	d.say("typed later")
	d.lose(directAfter)
	for d.m.direct.cancel != nil {
		d.send(<-d.m.direct.pieces) // lose dropped the command that reads
	}
	if len(o.asked) != 1 || o.asked[0].Prompt != "typed later" {
		t.Fatalf("asked %+v", o.asked)
	}
	d.wantView("sent before", textSending, "direct answer 1")
	if _, waits := d.m.outbox[d.m.tr.Outstanding()[0].ClientID]; !waits {
		t.Error("the waiting message is no longer sent when the server is back")
	}
}

func TestDirectStopRestoresOfflineMessage(t *testing.T) {
	d, be, o := directDriver(t)
	d.open()
	d.lose(1)
	d.say("first")
	d.say("second")
	o.say = func(ctx context.Context, delta func(string)) error {
		delta("begun")
		<-ctx.Done()
		return ctx.Err()
	}
	d.lose(directAfter)
	pieces := d.m.direct.pieces
	if pieces == nil {
		t.Fatal("Direct mode did not start the first question")
	}
	d.m.Update(<-pieces)
	d.key("esc")
	d.m.Update(<-pieces)
	if got := d.m.ta.Value(); got != "second" {
		t.Errorf("composer %q, want second", got)
	}
	if n := len(d.m.tr.Outstanding()); n != 0 {
		t.Errorf("%d messages still outstanding", n)
	}
	d.serverBack()
	d.feed(`{"type":"history","seq":0,"epoch":"e2","running":false,"entries":[]}`)
	if n := be.conn.promptCount(); n != 0 {
		t.Errorf("sent %d prompts after reconnecting", n)
	}
}

func TestDirectStopLeavesServerQueueAlone(t *testing.T) {
	d, _, _ := directDriver(t)
	d.open()
	d.m.tr.AddLocalUser("s1", "on server", nil)
	d.m.tr.Ack("s1", "queued")
	d.m.tr.AddLocalUser("d1", "in Direct", nil)
	d.m.tr.Ack("d1", "queued")
	d.m.direct.waiting = []string{"d1"}

	d.m.restoreToDirectBox()
	if got := d.m.ta.Value(); got != "in Direct" {
		t.Errorf("composer %q, want only the Direct message once", got)
	}
	if d.m.tr.local("d1") != nil || len(d.m.direct.waiting) != 0 {
		t.Error("Direct message still pending after Stop")
	}
	if it := d.m.tr.local("s1"); it == nil || it.State != Queued || it.Text != "on server" {
		t.Errorf("server message changed after Direct stop: %+v", it)
	}
}

func TestDirectModeInANewChat(t *testing.T) {
	d, be, _ := directDriver(t)
	d.open()
	d.key("ctrl+n")
	d.m.draftSent = true
	d.m.outbox["m1"] = outgoing{text: "first"}
	d.m.tr.AddLocalUser("m1", "first", nil)
	d.send(chatCreatedMsg{gen: d.m.gen, bot: "b1", err: errors.New("no route to host")})
	d.wantView("── Direct mode ──", "› first", "direct answer 1")
	d.serverBack()
	if len(be.got) != 1 || be.got[0].Chat != "" || d.m.chatID != "imported" {
		t.Errorf("imported %+v into %q", be.got, d.m.chatID)
	}
}

func TestDirectReturnRetriesFirstMessageWithFile(t *testing.T) {
	d, be, o := directDriver(t)
	d.open()
	d.key("ctrl+n")
	// Fail the first creation before the server sees it.
	d.m.sendWith("see file", []Attachment{{ID: "u", Name: "report.pdf"}}, false)
	d.send(chatCreatedMsg{gen: d.m.gen, bot: "b1", err: errors.New("no route to host")})
	if !d.m.direct.on || len(o.asked) != 0 {
		t.Fatal("the file should wait for the server in Direct mode")
	}
	d.serverBack()
	if be.created != 1 || d.m.chatID != "new-chat" {
		t.Fatalf("created %d chats on return, chat ID %q", be.created, d.m.chatID)
	}
	d.feed(`{"type":"history","seq":0,"epoch":"e9","entries":[]}`)
	if p := be.conn.prompts; len(p) != 1 || p[0].text != "see file" || len(p[0].atts) != 1 || p[0].atts[0] != "u" {
		t.Errorf("want one prompt with the file, got %+v", p)
	}
}

func TestDirectReturnLeavesEmptyDraftLocal(t *testing.T) {
	d, be, _ := directDriver(t)
	d.open()
	d.key("ctrl+n")
	d.key("f6")
	d.wantView("── Direct mode ──")
	d.key("f6")
	d.wantNotView("── Direct mode ──")
	if be.created != 0 || d.m.chatID != "" {
		t.Errorf("created %d chats for an empty draft, chat ID %q", be.created, d.m.chatID)
	}
}

func TestDirectModeMergesAndMoves(t *testing.T) {
	d, be, _ := directDriver(t)
	d.open()
	d.key("f6")
	d.wantView("until you press F6 again")
	d.say("one")
	be.entries = append(be.entries, sessions.Entry{ID: "e3", Type: "message", Message: []byte(`{"role":"user","content":"from the phone"}`)})
	d.key("f6")
	if len(be.got) != 1 || be.got[0].Resolution != "merge" || be.got[0].Expected != "e3" || be.got[0].Base != "e2" {
		t.Errorf("imported %+v", be.got)
	}
	d.open()
	d.key("f6")
	d.say("two")
	be.gone = true
	d.key("f6")
	if d.m.chatID != "imported" {
		t.Errorf("open chat %q", d.m.chatID)
	}
	d.wantView("deleted there")
}

func TestDirectModeStaysWhileTheServerIsBusy(t *testing.T) {
	d, be, o := directDriver(t)
	d.open()
	d.key("f6")
	d.say("one")
	be.fail = &client.Error{Status: 409, Code: "busy", Message: "a run is in flight"}
	d.key("f6")
	d.wantView("Still in Direct mode: a run is in flight", directMark+" ·")
	d.say("two")
	if len(o.asked) != 2 {
		t.Fatal("the chat cannot be used while the server is busy")
	}
	be.fail = nil
	d.serverBack()
	if len(be.got) != 2 || d.m.direct.on {
		t.Errorf("imported %+v, on %v", be.got, d.m.direct.on)
	}
}

func TestDirectModeFailureAndStop(t *testing.T) {
	d, _, o := directDriver(t)
	d.open()
	d.key("f6")
	o.say = func(_ context.Context, delta func(string)) error { delta("half an"); return errors.New("no credit") }
	d.say("one")
	d.wantView("Not sent: no credit", "r retries")
	d.wantNotView("half an")
	o.say = nil
	d.key("r")
	d.wantView("direct answer 2")
	if n := len(o.asked[1].History); n != 1 {
		t.Errorf("the failed turn went along: %d", n)
	}

	o.say = func(ctx context.Context, delta func(string)) error {
		delta("begun")
		<-ctx.Done()
		return ctx.Err()
	}
	// Read by hand: the driver gives up on a command that takes long, and
	// its reader would swallow the end.
	d.typeText("long")
	d.m.Update(keyMsg("enter"))
	pieces := d.m.direct.pieces
	d.m.Update(<-pieces)
	d.wantView("begun")
	d.say("queued")
	d.wantView(textQueuedLater)
	d.key("esc")
	d.m.Update(<-pieces)
	d.wantView("begun", "Stopped")
	if d.m.ta.Value() != "queued" || d.m.running {
		t.Errorf("composer %q, running %v", d.m.ta.Value(), d.m.running)
	}
	if th := d.m.direct.thread; len(th.Turns) != 2 || th.Turns[1].Answer != "begun" {
		t.Errorf("turns %+v", th.Turns)
	}
}

func TestDirectModeDuringServerAnswer(t *testing.T) {
	for _, event := range []string{"starting", "agent_start"} {
		t.Run(event, func(t *testing.T) {
			d, _, _ := directDriver(t)
			d.m.opts.Direct.Auto = false
			d.open()
			d.event(6, `{"type":"`+event+`"}`)
			d.key("f6")
			d.wantView("Wait for the answer, or stop it with Esc")
			if d.m.direct.on {
				t.Fatal("F6 interrupted a connected server answer")
			}

			d.lose(1)
			d.key("f6")
			if !d.m.direct.on || !d.m.direct.manual {
				t.Fatal("F6 did not enter manual Direct mode after disconnect")
			}
			if d.m.running || d.m.starting || d.m.tr.Running {
				t.Error("the interrupted server answer is still active")
			}
		})
	}
}

func TestDirectModeRefuses(t *testing.T) {
	d, _, o := directDriver(t)
	d.open()
	d.key("f6")
	d.say("/deepresearch tides")
	d.wantView("/deepresearch needs the server")
	if len(o.asked) != 0 || d.m.ta.Value() != "/deepresearch tides" {
		t.Errorf("asked %+v, box %q", o.asked, d.m.ta.Value())
	}
	d.m.setComposer("")
	d.say("!ls")
	d.wantView("Server commands need a connected regular chat")
	d.m.setComposer("")
	d.m.atts = []*attachment{{id: "a", state: attReady}}
	d.say("look")
	d.wantView("Direct mode sends text only")

	// Not set up: only F6 may start it.
	d, _, _ = directDriver(t)
	d.m.opts.Direct.Auto = false
	d.open()
	d.lose(directAfter + 3)
	d.wantView("Reconnecting…", "F6 Direct mode")
	// A bot without the web has none here either.
	d.m.bots[0].Web = false
	d.key("f6")
	d.wantView("no web access")
}

func TestStartWithoutServer(t *testing.T) {
	d, _, _ := directDriver(t)
	d.open() // remembers the chat
	store := d.m.opts.Direct.Store

	start := func() (*driver, *importBackend, *model) {
		d, be, o := directDriver(t)
		be.infoErr, be.botsErr = errors.New("no route"), errors.New("no route")
		o2 := d.m.opts.Direct
		o2.Store, o2.Offline, o2.Bots = store, true, []client.BotSummary{{Bot: bots.Bot{ID: "b1", Name: "Ada", Web: true}}}
		d.m.opts.LoadLast = func() (string, string) { return "b1", "c1" }
		d.run(d.m.loadBots(true))
		return d, be, o
	}
	d, _, o := start()
	d.wantView("Ada", "Hi! How can I help?", "── Direct mode ──")
	d.say("offline question")
	if len(o.asked) != 1 || len(o.asked[0].History) != 1 {
		t.Fatalf("asked %+v", o.asked)
	}

	// The program ends and starts again: the turn is there, and the next
	// one continues it.
	d.m.leaveDirect()
	d, be, o := start()
	d.wantView("Hi! How can I help?", "offline question", "direct answer 1")
	d.say("another")
	if len(o.asked[0].History) != 2 {
		t.Errorf("history %+v", o.asked[0].History)
	}
	be.infoErr, be.botsErr = nil, nil
	d.serverBack()
	if len(be.got) != 2 || be.got[0].Prompt != "offline question" || be.got[0].Base != "e2" {
		t.Errorf("imported %+v", be.got)
	}
}

// Turns of a chat that is not open any more are brought to the server when
// any chat opens.
func TestEarlierTurnsCatchUp(t *testing.T) {
	d, be, _ := directDriver(t)
	th := &direct.Thread{Bot: "b2", Chat: "", Turns: []client.Exchange{{ID: "t", Prompt: "q", Answer: "a"}}}
	if err := d.m.opts.Direct.Store.Save(th); err != nil {
		t.Fatal(err)
	}
	d.open()
	d.wantView("are saved on the server now (1)")
	if len(be.got) != 1 || d.m.unsynced.busy || len(d.m.opts.Direct.Store.Pending()) != 0 {
		t.Errorf("imported %+v", be.got)
	}
}

func TestTemporaryChatNeverGoesDirect(t *testing.T) {
	d, _, _ := directDriver(t)
	d.open()
	d.m.temp = &tempChat{bot: "b1", chat: "c1"}
	d.lose(directAfter + 2)
	d.wantView("Reconnecting…")
	d.key("f6")
	d.wantView("stays on the server")
	if d.m.direct.on {
		t.Error("on")
	}
}

// The end of an answer cannot be seen, so F6 may come just before it.
func TestDirectModeSwitchedOffDuringAnswer(t *testing.T) {
	d, _, o := directDriver(t)
	release := make(chan struct{})
	o.say = func(_ context.Context, delta func(string)) error {
		delta("late answer")
		<-release
		return nil
	}
	d.key("f6")
	d.typeText("question")
	d.m.Update(keyMsg("enter"))
	pieces := d.m.direct.pieces
	d.m.Update(<-pieces)
	d.key("f6")
	if !d.m.direct.on {
		t.Fatal("the answer was dropped")
	}
	close(release)
	_, cmd := d.m.Update(<-pieces)
	d.run(cmd)
	if d.m.direct.on {
		t.Error("still in Direct mode")
	}
	d.wantView("late answer")
}

// The server's history lacks the turns of Direct mode: what is looked up
// there by its place would be another message.
func TestDirectModeSharesAndBranchesNothing(t *testing.T) {
	d, be, _ := directDriver(t)
	d.open()
	be.info = &client.Info{ChatImport: true, Shares: true, API: 2}
	d.m.info = be.info
	d.key("f6")
	d.say("private question")
	d.say("another one")
	for _, act := range []func(){
		func() { d.command("/share") },
		func() { d.command("/share chat") },
		func() { d.key("alt+e") },
		func() { d.run(d.m.askAgainAt(len(d.m.tr.Items) - 4)) },
	} {
		d.m.tr.RemoveNotice(longNoticeKey)
		act()
		d.wantView("Leave Direct mode first")
	}
	if len(be.shareReq) != 0 || len(be.forkedAt) != 0 || !d.m.direct.on {
		t.Errorf("shared %+v, forked at %v, direct %v", be.shareReq, be.forkedAt, d.m.direct.on)
	}
}

func TestFailedDirectQuestionSurvivesTheReturn(t *testing.T) {
	d, _, o := directDriver(t)
	d.open()
	d.key("f6")
	o.say = func(context.Context, func(string)) error { return errors.New("no credit") }
	d.say("my long question")
	d.wantView("Not sent: no credit")
	d.key("f6")
	d.feed(`{"type":"history","seq":9,"epoch":"e2","running":false,"client_ids":true,"entries":[]}`)
	if d.m.direct.on {
		t.Fatal("still in Direct mode")
	}
	d.wantView("my long question", "Not sent: no credit", "r retries")
}
