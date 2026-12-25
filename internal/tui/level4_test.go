package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"git.buetow.org/assistants/internal/client"
)

// Tests of what API level 4 added to the terminal: temporary chats.

// level4 makes the fake server one of level 4 whose temporary chats
// end 58 minutes after the driver's clock (1000 s).
func (d *driver) level4() {
	d.send(infoMsg{info: &client.Info{API: 4, Shares: true, Temporary: true}})
	d.be.tempExpires = time.Unix(1000, 0).Add(58 * time.Minute)
}

// saved records what the screen writes to the state file.
type saved struct {
	last   []string
	drafts map[string]string
}

// openTemp starts the app with a state file behind it, opens c1 and
// then a temporary chat with its (empty) history.
func openTemp(t *testing.T) (*driver, *saved) {
	t.Helper()
	d := newDriver(t, 130)
	st := &saved{drafts: map[string]string{}}
	d.m.opts.SaveLast = func(bot, chat string) { st.last = append(st.last, bot+"/"+chat) }
	d.m.opts.SaveDraft = func(key, text string) { st.drafts[key] = text }
	d.m.opts.LoadDraft = func(key string) string { return st.drafts[key] }
	d.open()
	d.level4()
	d.command("/temp")
	d.feed(`{"type":"history","seq":0,"epoch":"t1","running":false,"chat":{"id":"temp-1","temporary":true,"expires":"1970-01-01T01:14:40Z"},"entries":[]}`)
	return d, st
}

func (s *saved) has(text string) bool {
	for _, l := range s.last {
		if strings.Contains(l, text) {
			return true
		}
	}
	for k, v := range s.drafts {
		if strings.Contains(k, text) || strings.Contains(v, text) {
			return true
		}
	}
	return false
}

func TestTempOpensAtOnceWithBannerAndMark(t *testing.T) {
	d, st := openTemp(t)
	if d.be.temps != 1 || d.m.chatID != "temp-1" || d.m.temp == nil {
		t.Fatalf("made %d, open %q", d.be.temps, d.m.chatID)
	}
	d.wantView("Temporary chat · not saved on this server, still sent to the model provider · ends in 58 min", "◌ Temporary · Ada")
	d.wantNotView("hello there") // the chat that was open is not on screen
	if st.has("temp-1") {
		t.Errorf("the temporary chat is in the saved state: %+v", st)
	}
	// Not among the server's chats: a row of its own, with its mark, in
	// the sidebar and in the switcher, while it is open.
	for _, c := range d.m.chats["b1"] {
		if c.ID == "temp-1" {
			t.Error("the temporary chat is in the chat list")
		}
	}
	d.key("ctrl+k")
	d.wantView("Ctrl-T new temporary chat")
	d.wantView("Ada / ◌ Temporary · 58 min")
	d.key("esc")
	// The moment moves with the stream's event; the banner follows.
	d.event(1, `{"type":"expires","expires":"1970-01-01T00:26:40Z"}`)
	d.wantView("ends in 10 min")
	d.command("/temp")
	d.wantView("This is a temporary chat already")
	if d.be.temps != 1 {
		t.Errorf("a second one was made: %d", d.be.temps)
	}
}

func TestTempDraftIsNeverWritten(t *testing.T) {
	d, st := openTemp(t)
	d.typeText("zebra secret")
	d.send(draftTickMsg{id: d.m.draftID})
	d.m.saveDraftNow()
	// Leaving for another chat keeps the text in memory and brings it back.
	d.key("ctrl+k")
	d.key("down")
	d.key("down")
	d.key("down")
	d.key("enter") // Ada / Espresso talk, after New chat and the temporary one
	if d.m.chatID != "c1" || d.m.temp != nil || d.m.tempAway == nil {
		t.Fatalf("open %q, away %v", d.m.chatID, d.m.tempAway)
	}
	if got := d.m.ta.Value(); got != "" {
		t.Errorf("the temporary chat's text travelled into c1: %q", got)
	}
	d.wantView("The temporary chat stays open until its time is up")
	d.m.ta.SetValue("")
	d.command("/temp")
	if d.m.chatID != "temp-1" || d.be.temps != 1 || d.m.ta.Value() != "zebra secret" {
		t.Errorf("back in %q (made %d) with %q", d.m.chatID, d.be.temps, d.m.ta.Value())
	}
	d.m.shutdown()
	if st.has("zebra") || st.has("temp-1") {
		t.Errorf("written to the state: %+v", st)
	}
}

func TestTempEndAsksAndDefaultsToNo(t *testing.T) {
	d, _ := openTemp(t)
	d.command("/end")
	d.wantView("End this temporary chat? Nothing of it is kept.")
	d.key("enter") // y/N: Enter is no
	if len(d.be.deleted) != 0 || d.m.temp == nil {
		t.Fatalf("Enter ended it: %v", d.be.deleted)
	}
	d.command("/end")
	d.key("y")
	if len(d.be.deleted) != 1 || d.be.deleted[0] != "b1/temp-1" {
		t.Fatalf("deleted %v", d.be.deleted)
	}
	if d.m.temp != nil || d.m.tempAway != nil || d.m.chatID != "" || d.m.undo != nil {
		t.Errorf("after /end: chat %q temp %v away %v undo %v", d.m.chatID, d.m.temp, d.m.tempAway, d.m.undo)
	}
	d.wantView("The temporary chat has ended: nothing of it is kept.")
	d.wantNotView("Temporary chat · not saved")
	d.command("/end")
	d.wantView("/end ends a temporary chat")
}

func TestTempClearEndsAndOpensAnotherWithoutUndo(t *testing.T) {
	d, _ := openTemp(t)
	d.command("/clear")
	if len(d.be.deleted) != 1 || d.be.temps != 2 || d.m.chatID != "temp-2" || d.m.undo != nil || d.m.tempAway != nil {
		t.Fatalf("deleted %v, made %d, open %q, undo %v", d.be.deleted, d.be.temps, d.m.chatID, d.m.undo)
	}
	d.wantView("Conversation cleared", "Temporary chat · not saved")
	d.wantNotView("/undo")
	if len(d.be.restored) != 0 {
		t.Error("restore was asked")
	}
}

func TestTempRefusesShareAndBranchInTheServersWords(t *testing.T) {
	d, _ := openTemp(t)
	d.feed(`{"type":"history","seq":3,"epoch":"t1","running":false,"chat":{"id":"temp-1","temporary":true},"entries":[
		{"id":"1","type":"message","message":{"role":"user","content":"first"}},
		{"id":"2","type":"message","message":{"role":"assistant","content":[{"type":"text","text":"one"}],"stopReason":"stop"}},
		{"id":"3","type":"message","message":{"role":"user","content":"second"}},
		{"id":"4","type":"message","message":{"role":"assistant","content":[{"type":"text","text":"two"}],"stopReason":"stop"}}]}`)
	d.command("/share")
	d.wantView("A temporary chat cannot be shared: a share is a copy that is kept. Export it as Markdown to keep", "it yourself.")
	d.command("/edit")
	d.wantView("A temporary chat cannot be branched: a branch would be a chat that is kept.")
	d.key("alt+e")
	d.wantView("A temporary chat cannot be branched")
	d.key("ctrl+x")
	d.wantView("r ask the last question again")
	d.wantNotView("e edit", "s share")
	d.key("esc")
	if d.be.called("fork") || d.be.called("share") {
		t.Errorf("the server was asked: %v", d.be.calls)
	}
	// /export works: the Markdown copy is the person's to keep.
	dir := t.TempDir()
	d.command("/export " + dir)
	if _, err := os.Stat(filepath.Join(dir, "Espresso talk.md")); err != nil || !d.be.called("export temp-1") {
		t.Errorf("export: %v\n%s", err, d.view())
	}
}

func TestTempAttachmentIsUploadedForTheChat(t *testing.T) {
	d, _ := openTemp(t)
	file := filepath.Join(t.TempDir(), "note.txt")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	d.command("/attach " + file)
	if len(d.be.tempUploads) != 1 || d.be.tempUploads[0] != "temp-1:"+file || len(d.be.uploads) != 0 {
		t.Fatalf("uploads: temp %v ordinary %v", d.be.tempUploads, d.be.uploads)
	}
	// Leaving the temporary chat does not store its file elsewhere: it
	// waits with the chat.
	d.key("ctrl+n")
	if len(d.m.atts) != 0 || len(d.be.uploads) != 0 {
		t.Errorf("the file travelled: %v, uploads %v", d.m.atts, d.be.uploads)
	}
	// A file attached before goes up again for the temporary chat, and
	// the one that waited there is back.
	d.command("/attach " + file)
	d.command("/temp")
	if len(d.be.uploads) != 1 || len(d.be.tempUploads) != 2 || len(d.m.atts) != 2 || d.m.atts[0].scope != "temp-1" || d.m.atts[1].scope != "temp-1" {
		t.Errorf("uploads: ordinary %v temp %v tray %v", d.be.uploads, d.be.tempUploads, d.m.atts)
	}
	// After its end the files of a temporary chat are not carried on.
	d.feed(`{"type":"closed","reason":"expired","message":"This temporary chat has ended."}`)
	d.key("ctrl+n")
	if len(d.m.atts) != 0 || len(d.be.uploads) != 1 {
		t.Errorf("after the end: tray %v, uploads %v", d.m.atts, d.be.uploads)
	}
	if dir := d.m.tempFileDir(); dir != "" {
		t.Errorf("an ordinary chat's editor file goes to %q", dir)
	}
}

func TestTempClosedShowsTheMessageAndDoesNotReconnect(t *testing.T) {
	for _, reason := range []string{"expired", "lost", "deleted"} {
		d, _ := openTemp(t)
		d.typeText("half a thought")
		opens := len(d.be.opens)
		msg := "This temporary chat has ended: nothing was said in it for 60 minutes."
		d.feed(`{"type":"closed","reason":"` + reason + `","message":"` + msg + `"}`)
		if !d.m.tempOver() || d.m.conn != nil || d.m.reconnecting || len(d.be.opens) != opens {
			t.Fatalf("%s: over %v conn %v reconnecting %v opens %d→%d", reason, d.m.tempOver(), d.m.conn, d.m.reconnecting, opens, len(d.be.opens))
		}
		d.wantView(msg, "/temp for a new temporary chat, Ctrl-K for your chats", "◌ Temporary (ended)")
		// Nothing can be sent; the words stay in the box.
		d.key("enter")
		if got := d.m.ta.Value(); got != "half a thought" || len(d.m.outbox) != 0 {
			t.Errorf("%s: composer %q, outbox %v", reason, got, d.m.outbox)
		}
		d.m.ta.SetValue("")
		d.command("/temp")
		if d.m.chatID != "temp-2" || !d.m.tempLive() || d.m.tempAway != nil {
			t.Errorf("%s: /temp opened %q", reason, d.m.chatID)
		}
	}
}

func TestTemp404IsItsEnd(t *testing.T) {
	d, _ := openTemp(t)
	opens := len(d.be.opens)
	d.send(recMsg{gen: d.m.gen, err: &client.Error{Status: 404, Message: "Not found. It may have been deleted.", Code: "not_found"}})
	if !d.m.tempOver() || len(d.be.opens) != opens || d.m.chatID != "temp-1" {
		t.Fatalf("over %v, opens %d→%d, chat %q", d.m.tempOver(), opens, len(d.be.opens), d.m.chatID)
	}
	d.wantView("This temporary chat has ended.", "/temp for a new temporary chat")
	// A refused upload with ?chat= says the same.
	d, _ = openTemp(t)
	file := filepath.Join(t.TempDir(), "note.txt")
	_ = os.WriteFile(file, []byte("x"), 0o600)
	d.be.tempUploadErr = &client.Error{Status: 404, Message: "This temporary chat has ended.", Code: "not_found"}
	d.command("/attach " + file)
	if !d.m.tempOver() {
		t.Error("a 404 on the upload did not end it")
	}
}

func TestTempQuitAsksOnceAndEndsIt(t *testing.T) {
	d, _ := openTemp(t)
	d.key("ctrl+c")
	d.key("ctrl+c")
	d.wantView("End the temporary chat? It is lost when you quit.")
	if d.quitted() || len(d.be.deleted) != 0 {
		t.Fatal("quit without asking")
	}
	d.key("n")
	if d.quitted() || !d.m.tempLive() {
		t.Fatal("no is not a quit")
	}
	d.command("/quit")
	d.key("y")
	if !d.quitted() || len(d.be.deleted) != 1 || d.be.deleted[0] != "b1/temp-1" {
		t.Errorf("quit %v, deleted %v", d.quitted(), d.be.deleted)
	}
	// One that was left behind another chat is ended too.
	d, _ = openTemp(t)
	d.key("ctrl+n")
	d.command("/quit")
	d.key("y")
	if !d.quitted() || len(d.be.deleted) != 1 {
		t.Errorf("away: quit %v, deleted %v", d.quitted(), d.be.deleted)
	}
}

// deletedTemps is the set of temporary chats the fake server was asked
// to end, as "bot/chat".
func deletedTemps(d *driver) map[string]bool {
	got := map[string]bool{}
	for _, id := range d.be.deleted {
		got[id] = true
	}
	return got
}

// The screen used to keep at most the open temporary chat and one left
// behind it. A third one opened from the list then dropped out of the
// quit warning and of the cleanup that follows a yes.
func TestTempQuitTracksEveryChatOpenedThisSession(t *testing.T) {
	d, _ := openTemp(t)
	d.key("ctrl+n") // temp-1 stays open on the server
	d.listed()      // lost-1 and lost-2, as /temp list would show them
	d.command("/temp list")
	d.key("enter") // lost-1
	d.feed(`{"type":"history","seq":0,"epoch":"t2","running":false,"chat":{"id":"lost-1","temporary":true},"entries":[]}`)
	d.key("ctrl+n")
	d.command("/temp list")
	d.key("down")
	d.key("enter") // lost-2
	d.feed(`{"type":"history","seq":0,"epoch":"t3","running":false,"chat":{"id":"lost-2","temporary":true},"entries":[]}`)
	if d.m.chatID != "lost-2" || !d.m.tempLive() {
		t.Fatalf("open %q temp %v", d.m.chatID, d.m.temp)
	}
	d.command("/quit")
	d.wantView("End 3 temporary chats? They are lost when you quit.")
	if d.quitted() || len(d.be.deleted) != 0 {
		t.Fatal("quit without asking")
	}
	d.key("y")
	got := deletedTemps(d)
	if !d.quitted() || !got["b1/temp-1"] || !got["b1/lost-1"] || !got["b2/lost-2"] || len(got) != 3 {
		t.Errorf("quit %v, deleted %v", d.quitted(), d.be.deleted)
	}

	// Ending the last chat the old pair still remembered must not hide
	// an earlier one that this session opened and left.
	d, _ = openTemp(t)
	d.key("ctrl+n")
	d.listed()
	d.command("/temp list")
	d.key("enter")
	d.feed(`{"type":"history","seq":0,"epoch":"t2","running":false,"chat":{"id":"lost-1","temporary":true},"entries":[]}`)
	d.key("ctrl+n")
	d.command("/temp list")
	d.key("down")
	d.key("d")
	d.key("y") // ending lost-2 refreshes the picker
	d.key("d")
	d.key("y") // ends lost-1
	got = deletedTemps(d)
	if !got["b2/lost-2"] || !got["b1/lost-1"] || len(got) != 2 {
		t.Fatalf("deleted before quit: %v", d.be.deleted)
	}
	d.command("/quit")
	d.wantView("End the temporary chat? It is lost when you quit.")
	if d.quitted() {
		t.Fatal("quit without asking about the remaining temporary chat")
	}
	d.key("y")
	got = deletedTemps(d)
	if !d.quitted() || !got["b1/temp-1"] {
		t.Errorf("quit %v, deleted %v", d.quitted(), d.be.deleted)
	}
}

func TestTempRefusalsAreTheServersSentences(t *testing.T) {
	d := newDriver(t, 130)
	d.open()
	d.level4()
	d.be.tempErr = &client.Error{Status: 429, Message: "There are already 5 temporary chats. Close one of them first.", Code: "temporary_limit"}
	d.command("/temp")
	d.wantView("There are already 5 temporary chats. Close one of them first.")
	// 403 temporary_off is not a refused password.
	d.be.tempErr = &client.Error{Status: 403, Message: "Temporary chats are off: the server has no memory-only scratch space.", Code: "temporary_off"}
	d.command("/temp")
	d.wantView("Temporary chats are off: the server has no memory-only scratch space.")
	if d.m.signingIn || d.m.chatID != "c1" {
		t.Errorf("signing in %v, chat %q", d.m.signingIn, d.m.chatID)
	}
	d.level3()
	d.be.tempErr = nil
	d.command("/temp")
	d.wantView("The server is too old for this (it needs assistants 0.4.2 or newer).")
	if d.be.temps != 0 {
		t.Error("an old server was asked for a temporary chat")
	}
}

func TestTempOpenedByIDIsTakenOutOfTheSavedState(t *testing.T) {
	d := newDriver(t, 130)
	st := &saved{drafts: map[string]string{}}
	d.m.opts.SaveLast = func(bot, chat string) { st.last = append(st.last, bot+"/"+chat) }
	d.m.opts.Chat = "tX"
	d.send(botsMsg{bots: d.be.bots, first: true})
	d.feed(`{"type":"history","seq":0,"epoch":"t1","running":false,"chat":{"id":"tX","temporary":true,"expires":"1970-01-01T01:14:40Z"},"entries":[]}`)
	if d.m.temp == nil || st.last[len(st.last)-1] != "b1/" {
		t.Errorf("temp %v, saved %v", d.m.temp, st.last)
	}
	d.wantView("Temporary chat · not saved", "ends in 58 min")
}

func TestScheduledTitleComesFromTheChat(t *testing.T) {
	d := newDriver(t, 130)
	d.send(botsMsg{bots: d.be.bots, first: true})
	d.level3()
	d.feed(`{"type":"history","seq":0,"epoch":"e1","running":false,"chat":{"id":"c1","scheduled_by":"gone","scheduled_title":"Morning news"},"entries":[]}`)
	d.wantView("From the scheduled task Morning news")
	if d.be.called("schedules") {
		t.Errorf("the list was asked for a name the chat has: %v", d.be.calls)
	}
}

// While the server makes none it said why with its info: /temp prints
// that sentence and asks nothing.
func TestTempOffIsSaidWithoutARoundTrip(t *testing.T) {
	d := newDriver(t, 130)
	d.open()
	off := "This server has no scratch space for temporary chats."
	d.send(infoMsg{info: &client.Info{API: 4, TemporaryReason: off}})
	d.be.tempErr = &client.Error{Status: 500, Message: "the server was asked"}
	d.command("/temp")
	d.wantView(off)
	d.wantNotView("the server was asked")
	if d.be.temps != 0 || d.m.chatID != "c1" {
		t.Errorf("temps %d, chat %q", d.be.temps, d.m.chatID)
	}
}

// listed is two open temporary chats on the fake server: one another
// client left behind, one with another bot.
func (d *driver) listed() {
	now := time.Unix(1000, 0)
	d.be.tempList = []client.TemporaryChat{
		{Bot: "b1", BotName: "Ada", ID: "lost-1", Name: "Temporary chat", Created: now, Expires: now.Add(41 * time.Minute)},
		{Bot: "b2", BotName: "Bob", ID: "lost-2", Name: "Tax notes", Created: now, Expires: now.Add(time.Hour), Running: true},
	}
}

// The limit's sentence comes with the way to the others, and /temp
// list shows them: who, until when, and keys to open or end one.
func TestTempLimitPointsToTheListWhichOpensOne(t *testing.T) {
	d := newDriver(t, 130)
	d.open()
	d.level4()
	d.listed()
	d.be.tempErr = &client.Error{Status: 429, Message: "There are already 5 temporary chats. Close one of them first.", Code: "temporary_limit"}
	d.command("/temp")
	d.wantView("There are already 5 temporary chats. Close one of them first.", "/temp list shows them", "/temp end-all ends them")
	d.command("/temp list")
	d.wantView("temporary chats (2 of 5)", "Ada / Temporary chat", "ends in 41 min", "Bob / Tax notes", "answering", "Enter opens · d ends it · D ends all · Esc")
	// Enter opens the chosen one as a temporary chat: the server has
	// its history, and nothing of it reaches the saved state.
	d.key("enter")
	if d.m.chatID != "lost-1" || d.m.botID != "b1" || !d.m.tempLive() || d.m.mode != modeChat {
		t.Fatalf("opened %q/%q, temp %v, mode %v", d.m.botID, d.m.chatID, d.m.temp, d.m.mode)
	}
	d.feed(`{"type":"history","seq":0,"epoch":"t1","running":false,"chat":{"id":"lost-1","temporary":true,"expires":"1970-01-01T00:57:40Z"},"entries":[]}`)
	d.wantView("Temporary chat · not saved", "ends in 41 min")
	d.command("/temp list")
	d.wantView("Ada / Temporary chat (open here)")
}

func TestTempListEndsOneAndAll(t *testing.T) {
	d := newDriver(t, 130)
	d.open()
	d.level4()
	d.command("/temp list")
	d.wantView("No temporary chats are open.")
	d.listed()
	d.command("/temp list")
	d.key("down")
	d.key("d")
	d.wantView("End the temporary chat with Bob? Nothing of it is kept.")
	d.key("enter") // not an answer: there is no undo
	if len(d.be.deleted) != 0 {
		t.Fatalf("Enter ended it: %v", d.be.deleted)
	}
	d.command("/temp list")
	d.key("down")
	d.key("d")
	d.key("y")
	if len(d.be.deleted) != 1 || d.be.deleted[0] != "b2/lost-2" {
		t.Fatalf("deleted %v", d.be.deleted)
	}
	// The list comes back without it.
	d.wantView("temporary chats (1 of 5)", "Ada / Temporary chat")
	d.wantNotView("Bob / Tax notes")
	d.key("D")
	d.wantView("End all temporary chats, on every device? Nothing of them is kept.")
	d.key("y")
	if d.be.tempEndAlls != 1 {
		t.Errorf("end all: %d", d.be.tempEndAlls)
	}
	d.wantView("Ended 1 temporary chat: nothing of it is kept.")
	// As a command, with the same question.
	d.listed()
	d.command("/temp end-all")
	d.key("n")
	if d.be.tempEndAlls != 1 {
		t.Error("no was taken for yes")
	}
	d.command("/temp end-all")
	d.key("y")
	d.wantView("Ended 2 temporary chats: nothing of them is kept.")
	d.command("/temp nonsense")
	d.wantView("usage: /temp · /temp list · /temp end-all")
	// An old server has no such list.
	d.level3()
	d.command("/temp list")
	d.wantView("The server is too old for this")
}

func TestTempEndAllKeepsAChatParkedBeforeTheReply(t *testing.T) {
	d, _ := openTemp(t)
	d.key("ctrl+n")
	d.be.tempList = []client.TemporaryChat{{Bot: "b1", ID: "temp-1"}}
	d.command("/temp end-all")
	if d.be.tempEndAlls != 0 {
		t.Fatal("End All ran without confirmation")
	}
	cmd := d.m.confirmKey(keyMsg("y"))
	if cmd == nil {
		t.Fatal("confirming End All did not start a request")
	}
	// Deliver the reply only after a newer server chat is open and parked.
	reply := cmd()
	if d.be.tempEndAlls != 1 || len(d.be.tempList) != 0 {
		t.Fatal("the fake server did not end its original chat")
	}
	d.be.tempList = []client.TemporaryChat{{Bot: "b2", ID: "new-temp"}}
	d.command("/temp list")
	d.key("enter")
	d.feed(`{"type":"history","seq":0,"epoch":"t2","running":false,"chat":{"id":"new-temp","temporary":true},"entries":[]}`)
	d.key("ctrl+n")
	d.send(reply)

	d.command("/quit")
	if d.quitted() {
		t.Fatal("quit skipped the warning for the newer temporary chat")
	}
	d.wantView("End the temporary chat? It is lost when you quit.")
	d.key("y")
	if !d.quitted() || len(d.be.deleted) != 1 || d.be.deleted[0] != "b2/new-temp" {
		t.Fatalf("quit %v, deleted %v", d.quitted(), d.be.deleted)
	}
}

// A chat opened by its id alone (the saved last chat, `chat -c`) whose
// stream is refused with temporary_ended is shown as an ended temporary
// chat, not replaced by "This chat no longer exists": the server's
// code says what the id was.
func TestEndedTemporaryChatOpenedByIDShowsItsEnd(t *testing.T) {
	d := newDriver(t, 130)
	st := &saved{drafts: map[string]string{}}
	d.m.opts.SaveLast = func(bot, chat string) { st.last = append(st.last, bot+"/"+chat) }
	d.m.opts.Chat = "tX"
	d.send(botsMsg{bots: d.be.bots, first: true})
	opens := len(d.be.opens)
	d.send(recMsg{gen: d.m.gen, err: &client.Error{Status: 404, Message: "This temporary chat has ended.", Code: "temporary_ended"}})
	if !d.m.tempOver() || d.m.chatID != "tX" || len(d.be.opens) != opens || d.m.reconnecting {
		t.Fatalf("over %v, chat %q, opens %d→%d", d.m.tempOver(), d.m.chatID, opens, len(d.be.opens))
	}
	d.wantView("This temporary chat has ended.", "/temp for a new temporary chat", "◌ Temporary (ended)")
	d.wantNotView("This chat no longer exists.")
	if st.last[len(st.last)-1] != "b1/" {
		t.Errorf("the id stayed in the saved state: %v", st.last)
	}
	// An unknown id is a chat that no longer exists, as before.
	d = newDriver(t, 130)
	d.m.opts.Chat = "gone"
	d.send(botsMsg{bots: d.be.bots, first: true})
	d.send(recMsg{gen: d.m.gen, err: &client.Error{Status: 404, Message: "Not found. It may have been deleted.", Code: "not_found"}})
	if d.m.temp != nil {
		t.Error("a plain 404 made a temporary chat")
	}
	d.wantView("This chat no longer exists.")
}
