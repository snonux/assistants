package tui

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"git.buetow.org/assistants/internal/client"
)

// Tests of what the terminal client shares with the web UI beyond
// chatting: signing in again, the server's state, bots, chats, drafts
// and follow-ups. (parity_more_test.go has the rest.)

// fakeEditor makes the model's editor a function: edit gets the file's
// text and returns what the user "saved".
func (d *driver) fakeEditor(edit func(text string) string) {
	d.m.execProcess = func(c *exec.Cmd, done func(error) tea.Msg) tea.Cmd {
		file := c.Args[len(c.Args)-1]
		return func() tea.Msg {
			data, _ := os.ReadFile(file)
			_ = os.WriteFile(file, []byte(edit(string(data))), 0o600)
			return done(nil)
		}
	}
}

// command sends a slash command as typed and entered. The completion
// popup is skipped: it has its own tests.
func (d *driver) command(text string) {
	d.t.Helper()
	d.m.ta.SetValue(text)
	d.m.popup = nil
	d.key("enter")
}

// ---- 1: a refused password asks for it without quitting ----

func TestRefusedPasswordAsksAndSignsInWithoutLosingTheScreen(t *testing.T) {
	d := newDriver(t, 100)
	var tried []string
	d.m.opts.SignIn = func(pw string) (string, error) {
		tried = append(tried, pw)
		if pw == "guess again" {
			return "", &client.Error{Status: 401, Code: "auth", Message: "Wrong password, or too many wrong tries: wait a minute."}
		}
		if pw != "right" {
			return "", &client.Error{Status: 401, Code: "auth", Message: "wrong password, or too many wrong tries: wait a minute"}
		}
		return "", nil
	}
	d.open()
	d.typeText("half a thought")
	d.send(recMsg{gen: d.m.gen, err: &client.Error{Status: 401}})
	d.wantView("The server refused the password. Sign in again:")
	d.wantNotView("run `assistants login`")
	d.typeText("guess")
	d.wantNotView("guess") // not echoed
	d.key("enter")
	d.wantView("wrong password, or too many wrong tries: wait a minute. Try again:") // the server's words
	d.typeText("guess again")
	d.key("enter")
	d.wantView("Wrong password, or too many wrong tries: wait a minute. Try again:")
	opens := len(d.be.opens)
	d.typeText("right")
	d.key("enter")
	if strings.Join(tried, ",") != "guess,guess again,right" {
		t.Errorf("tried %v", tried)
	}
	if d.m.mode != modeChat || len(d.be.opens) != opens+1 || d.be.opens[opens].chat != "c1" {
		t.Errorf("signed in: mode %v, opens %+v", d.m.mode, d.be.opens)
	}
	d.wantView("Signed in.")
	if d.m.ta.Value() != "half a thought" {
		t.Errorf("the composer's text must survive: %q", d.m.ta.Value())
	}
}

func TestRefusedPasswordAtStartAndEscForLater(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	be := newBackend()
	be.botsErr = errRefused
	m := New(Options{Backend: be, Now: func() time.Time { return time.Unix(1000, 0) }, SignIn: func(string) (string, error) {
		be.botsErr = nil
		return "Not saved: the config file uses password_cmd.", nil
	}})
	d := &driver{t: t, m: m, be: be}
	d.send(tea.WindowSizeMsg{Width: 100, Height: 30})
	d.send(botsMsg{err: be.botsErr, first: true})
	d.wantView("Sign in again:")
	d.typeText("pw")
	d.key("enter")
	if d.m.botID != "b1" || d.m.err != "" {
		t.Errorf("after signing in the bots load and a chat opens: bot %q err %q", d.m.botID, d.m.err)
	}
	if !strings.Contains(d.m.notify, "Not saved: the config file uses password_cmd.") {
		t.Errorf("notify = %q", d.m.notify)
	}
	// Esc: later. The next refusal asks again.
	d.send(recMsg{gen: d.m.gen, err: &client.Error{Status: 403}})
	d.wantView("Sign in again:")
	d.key("esc")
	if d.m.mode != modeChat || d.m.signingIn {
		t.Error("Esc leaves the question")
	}
	d.send(actionMsg{what: "x", err: errRefused})
	d.wantView("Sign in again:")
}

func TestWithoutSignInTheRefusalNamesTheCommand(t *testing.T) {
	d := newDriver(t, 80)
	d.open()
	d.send(recMsg{gen: d.m.gen, err: &client.Error{Status: 401}})
	d.wantView("run `assistants login`")
}

// ---- 2: readiness, providers, usage, model availability ----

func TestNoProviderKeyIsSaidAndStays(t *testing.T) {
	d := newDriver(t, 140)
	d.open()
	d.send(infoMsg{info: &client.Info{Providers: map[string]bool{"ollama": false, "openrouter": false}}})
	d.wantView("The server has no LLM API key")
	d.send(expireNotifyMsg{id: d.m.notifyID})
	d.wantView("no LLM key on the server")
	d.wantNotView("The server has no LLM API key")
	d.send(infoMsg{info: d.m.info}) // said once, not at every refresh
	d.wantNotView("The server has no LLM API key")
}

func TestServerStillStartingShowsSettingUpThenOpensTheStarterBot(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	be := newBackend()
	list := be.bots
	be.bots = nil
	notReady := false
	be.info = &client.Info{Ready: &notReady}
	m := New(Options{Backend: be, Now: func() time.Time { return time.Unix(1000, 0) }})
	d := &driver{t: t, m: m, be: be}
	d.send(tea.WindowSizeMsg{Width: 100, Height: 30})
	d.send(botsMsg{first: true})
	d.send(infoMsg{info: be.info})
	d.wantView(textSettingUp)
	be.bots, be.info = list, &client.Info{}
	d.send(infoMsg{info: be.info}) // ready now: the bots are asked for again
	if d.m.noBots || d.m.botID != "b1" {
		t.Errorf("the starter bot opens: noBots %v bot %q", d.m.noBots, d.m.botID)
	}
}

func usage(req, limReq, tok, limTok int64) *client.Info {
	info := &client.Info{ResetsAt: time.Date(2026, 12, 20, 0, 0, 0, 0, time.Local)}
	info.Usage.Requests, info.Usage.Tokens = req, tok
	info.Limits.Requests, info.Limits.Tokens = limReq, limTok
	return info
}

func TestUsageAndLimits(t *testing.T) {
	if got := budgetLine(usage(212, 3000, 0, 0)); got != "Today: 212 of 3000 requests" {
		t.Error(got)
	}
	if got := budgetLine(usage(3000, 3000, 0, 0)); got != "Today's budget is used up. It resets at 00:00." {
		t.Error(got)
	}
	if got := budgetLine(usage(5, 0, 0, 0)); got != "" {
		t.Errorf("no limit, no line: %q", got)
	}
	if got := usageText(usage(7, 0, 900, 0)); !strings.HasSuffix(got, "No limit is set.") {
		t.Error(got)
	}
	if got := usageText(nil); got == "" {
		t.Error("before the server answered there is still a sentence")
	}
	d := newDriver(t, 150)
	d.open()
	d.send(infoMsg{info: usage(212, 3000, 0, 0)})
	// The side panel's foot: the limit is written short where the whole
	// number would wrap onto a row of its own.
	d.wantView("Today: 212 of 3k requests")
	if strings.Contains(d.m.statusLine(), "Today") {
		t.Error("under 80 % the status line says nothing")
	}
	d.send(infoMsg{info: usage(100, 3000, 29_000_000, 30_000_000)}) // the tokens run out first
	if !strings.Contains(d.m.statusLine(), "Today: 100 of 3000 requests") {
		t.Errorf("from 80 %% the status line shows it: %q", d.m.statusLine())
	}
	d.command("/usage")
	if !strings.Contains(d.m.notify, "100 of") || !strings.Contains(d.m.notify, "tokens") || !strings.Contains(d.m.notify, "Resets at 00:00.") {
		t.Errorf("/usage = %q", d.m.notify)
	}
}

func TestUnavailableModelIsRefusedWithItsReason(t *testing.T) {
	d := newDriver(t, 100)
	d.open()
	d.command("/model other/unavailable")
	d.wantView("nope is unavailable: no key for other")
	if d.m.mode != modeChat || d.be.conn.promptCount() != 0 {
		t.Error("nothing is switched or sent")
	}
}

// ---- 3: bots ----

func lastPatch(d *driver) map[string]any {
	d.t.Helper()
	if len(d.be.patches) == 0 {
		d.t.Fatal("nothing was saved")
	}
	return d.be.patches[len(d.be.patches)-1]
}

func TestBotFormSavesNamePersonaThinkingAndWeb(t *testing.T) {
	d := newDriver(t, 110)
	d.open()
	d.command("/settings")
	d.wantView("Edit Ada", "Name", "Persona", "Thinking", "Web access", "Skills", "Tools", "Everything", "Accent")

	d.key("enter") // Name
	for range "Ada" {
		d.key("backspace")
	}
	d.typeText("Lin")
	d.key("enter")
	if lastPatch(d)["name"] != "Lin" || d.m.bots[0].Name != "Lin" {
		t.Fatalf("name: %v", lastPatch(d))
	}
	d.wantView("Edit Lin", "Saved. It applies from your next message.")

	d.fakeEditor(func(old string) string { return old + "You teach cooking.\n" })
	d.key("down") // Role
	d.key("down")
	d.key("enter") // Persona, through the editor, as it was saved
	if lastPatch(d)["persona"] != "You teach cooking.\n" {
		t.Errorf("persona: %v", lastPatch(d))
	}
	d.wantView("You teach cooking.") // back in the form, on the row
	d.key("down")
	d.key("down")
	d.key("enter") // Thinking: a list of the levels
	d.wantView("Off (fastest)", "minimal", "high")
	d.key("down")
	d.key("down")
	d.key("enter")
	if lastPatch(d)["thinking"] != "low" {
		t.Errorf("thinking: %v", lastPatch(d))
	}
	d.key("down")
	d.key("enter") // Web access: a switch
	if lastPatch(d)["web"] != true {
		t.Errorf("web: %v", lastPatch(d))
	}
	d.wantView("on: it can search the web")
}

func TestBotFormModelSkillsToolsAndAccent(t *testing.T) {
	d := newDriver(t, 110)
	d.open()
	d.be.skills["cook"] = "---\ndescription: How to cook\n---\n"
	d.be.skills["bake"] = "# Baking"
	row := func(n int) {
		d.m.closeOverlay() // a save comes back to the form
		d.command("/bot edit")
		for range n + 1 { // the rows counted from Persona: Name and Role come before
			d.key("down")
		}
		d.key("enter")
	}
	row(2) // Model: the picker; a model without a key cannot be picked
	d.wantView("Model of Ada", "nope", "unavailable: no key for other")
	d.key("down")
	d.key("enter")
	if len(d.be.patches) != 0 {
		t.Fatal("an unavailable model is not saved")
	}
	d.key("down")
	d.key("enter")
	if lastPatch(d)["model"] != "mac-studio-sim/gemma4-31b" {
		t.Errorf("model: %v", lastPatch(d))
	}
	row(10) // Skills: marks, and the list stays open
	d.wantView("bake", "cook", "How to cook")
	d.key("enter")
	d.key("down")
	d.key("enter")
	if got := lastPatch(d)["skills"].([]string); strings.Join(got, ",") != "bake,cook" {
		t.Errorf("skills: %v", got)
	}
	d.wantView("✓ bake", "✓ cook")
	d.key("enter") // cook off again
	if got := lastPatch(d)["skills"].([]string); strings.Join(got, ",") != "bake" {
		t.Errorf("skills: %v", got)
	}
	d.key("esc") // back to the form, not out of it
	d.wantView("Edit Ada")
	row(11) // Tools
	d.wantView("Everything", "No shell", "Chat only")
	d.key("down")
	d.key("enter")
	if got := lastPatch(d)["disabled_tools"].([]string); strings.Join(got, ",") != "bash" {
		t.Errorf("tools: %v", got)
	}
	row(12) // Accent
	d.key("down")
	d.key("enter")
	if got := lastPatch(d)["accent"].(string); !client.ValidAccent(got) {
		t.Errorf("accent: %v", got)
	}
}

func TestBotNewDuplicateDeleteAvatar(t *testing.T) {
	d := newDriver(t, 100)
	d.open()
	d.command("/bot new Lin") // the form of a new bot, on "Create bot"
	if d.be.called("create Lin") {
		t.Fatal("nothing is created before Enter on Create bot")
	}
	d.key("enter")
	if !d.be.called("create Lin") || d.m.botID != "b9" || d.m.chatID != "" {
		t.Fatalf("new: calls %v, open %s/%q", d.be.calls, d.m.botID, d.m.chatID)
	}
	d.wantView("Lin is ready.")
	d.send(botsMsg{bots: d.be.bots}) // the server's list again
	d.send(d.m.openChat("b1", "c1"))
	d.command("/bot duplicate")
	if !d.be.called("duplicate b1") || d.m.botID != "b8" {
		t.Errorf("duplicate: %v, bot %s", d.be.calls, d.m.botID)
	}
	pic := filepath.Join(t.TempDir(), "a.png")
	if err := os.WriteFile(pic, []byte("PNG"), 0o600); err != nil {
		t.Fatal(err)
	}
	d.send(botsMsg{bots: d.be.bots})
	d.send(d.m.openChat("b1", "c1"))
	d.command("/bot avatar " + pic)
	if !d.be.called("avatar b1 PNG") {
		t.Errorf("avatar: %v", d.be.calls)
	}
	d.wantView("Ada has a new picture.")
	d.command("/bot delete")
	d.wantView("Delete Ada?", "Its chats and its memory move to the trash")
	d.key("n")
	if d.be.called("delete-bot") {
		t.Fatal("any key but y keeps the bot")
	}
	d.command("/bot delete")
	d.key("y")
	if !d.be.called("delete-bot b1") || d.m.botID != "b2" {
		t.Errorf("delete: %v, now %s", d.be.calls, d.m.botID)
	}
	d.wantView("Deleted Ada.")
	d.command("/bot nonsense")
	d.wantView("usage: /bot")
}

func TestSidebarListsBotsByActivityWithPreviewAndAccent(t *testing.T) {
	d := newDriver(t, 140)
	d.open()
	later := time.Unix(950, 0)
	list := []client.BotSummary{d.be.bots[0], d.be.bots[1], {LastActive: &later, LastPreview: "see  you\ntomorrow", LastRole: "user"}}
	list[1].Running = 1
	list[2].ID, list[2].Name, list[2].Accent = "b3", "Zoe", client.Accents[1]
	d.send(botsMsg{bots: list})
	v := d.view()
	if !(strings.Index(v, "Zoe") < strings.Index(v, "Ada") && strings.Index(v, "Ada") < strings.Index(v, "Grace")) {
		t.Errorf("newest activity first, never active last:\n%s", v)
	}
	d.wantView("You: see you tomorrow")
	if accentStyle(client.Accents[1]).GetForeground() == accentStyle("nonsense").GetForeground() {
		t.Error("a valid accent tints, anything else does not")
	}
	if botPreview(client.BotSummary{}) != "No chats yet" {
		t.Errorf("a bot without chats says so: %q", botPreview(client.BotSummary{}))
	}
}

func TestStatusLineKeepsItsWidthWithATintedName(t *testing.T) {
	d := newDriver(t, 80)
	d.be.bots[0].Accent = client.Accents[0]
	d.open()
	line := d.m.statusLine()
	if w := strings.Count(line, "") - 1; !strings.Contains(line, "Ada · gemma4 31B") || w < 80 {
		t.Errorf("status = %q (%d cells)", line, w)
	}
}

func TestOpeningABotContinuesOnlyARecentChat(t *testing.T) {
	d := newDriver(t, 80)
	old := time.Unix(1000, 0).Add(-7 * time.Hour)
	d.be.bots[1].LastChat, d.be.bots[1].LastActive = "g1", &old
	d.open() // Ada: active 100 s ago → her last chat
	if d.m.chatID != "c1" {
		t.Fatalf("recent: %q", d.m.chatID)
	}
	d.key("ctrl+k")
	d.typeText("Grace")
	d.key("enter") // the bot's own row: 7 h ago → a new chat
	if d.m.botID != "b2" || d.m.chatID != "" {
		t.Errorf("older than 6 h starts a new chat: %s/%q", d.m.botID, d.m.chatID)
	}
	be := newBackend()
	now := time.Unix(100000, 0)
	stale := now.Add(-7 * time.Hour)
	be.bots[0].LastActive = &stale
	m := New(Options{Backend: be, Now: func() time.Time { return now }})
	(&driver{t: t, m: m, be: be}).send(botsMsg{bots: be.bots, first: true})
	if m.botID != "b1" || m.chatID != "" {
		t.Errorf("at start too: %s/%q", m.botID, m.chatID)
	}
}

// The night after an answer the last chat is older than 6 h, but what is
// unread must open and not an empty chat.
func TestOpeningABotShowsItsUnreadAnswerHoweverOld(t *testing.T) {
	m := New(Options{Backend: newBackend(), Now: func() time.Time { return time.Unix(100000, 0) }})
	recent, old := time.Unix(99000, 0), time.Unix(100000, 0).Add(-20*time.Hour)
	for name, c := range map[string]struct {
		bot  client.BotSummary
		want string
	}{
		"old":                 {client.BotSummary{LastChat: "u", LastActive: &old, Unread: 1, UnreadChat: "u"}, "u"},
		"not the last chat":   {client.BotSummary{LastChat: "c", LastActive: &recent, Unread: 1, UnreadChat: "u"}, "u"},
		"server only counts":  {client.BotSummary{LastChat: "c", LastActive: &old, Unread: 1}, "c"},
		"old and all is read": {client.BotSummary{LastChat: "c", LastActive: &old}, ""},
	} {
		if got := m.continueChat(c.bot); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}

// ---- 4: chats ----

func TestSwitcherRenamesAndDeletesAChatThatIsNotOpen(t *testing.T) {
	d := newDriver(t, 100)
	d.open()
	d.key("ctrl+k")
	d.typeText("tax")
	d.key("ctrl+r")
	d.wantView("Name of this chat")
	d.typeText("Taxes 2026")
	d.key("enter")
	if !d.be.called("rename b1/c2=Taxes 2026") {
		t.Fatalf("calls %v", d.be.calls)
	}
	d.key("ctrl+k")
	d.typeText("tax")
	d.key("ctrl+d")
	if len(d.be.deleted) != 1 || d.be.deleted[0] != "b1/c2" || d.m.chatID != "c1" {
		t.Fatalf("deleted %v, open chat %q", d.be.deleted, d.m.chatID)
	}
	if !strings.Contains(d.m.notify, `Deleted "tax questions"`) || !strings.Contains(d.m.notify, "/undo") {
		t.Errorf("notify = %q", d.m.notify)
	}
	d.key("ctrl+z")
	if len(d.be.restored) != 1 || d.be.restored[0] != "b1/c2" || d.m.chatID != "c1" {
		t.Errorf("undo puts it back into the list and opens nothing: %v, %q", d.be.restored, d.m.chatID)
	}
	d.wantView("The chat is back in the list.")
	// A bot's row has no chat to rename or delete.
	d.key("ctrl+k")
	d.typeText("Grace")
	d.key("ctrl+d")
	if len(d.be.deleted) != 1 {
		t.Error("a bot's row deletes nothing")
	}
}

func TestDeletingTheOpenChatFromTheSwitcherLeavesADraft(t *testing.T) {
	d := newDriver(t, 100)
	d.open()
	d.key("ctrl+k")
	d.typeText("Espresso")
	d.key("ctrl+d")
	if d.m.chatID != "" || d.m.undo == nil || d.m.undo.listOnly {
		t.Fatalf("chat %q undo %+v", d.m.chatID, d.m.undo)
	}
	d.key("ctrl+z")
	if d.m.chatID != "c1" {
		t.Errorf("undo reopens the chat that was open: %q", d.m.chatID)
	}
}

func TestDraftTextBelongsToItsChatAndIsSaved(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	saved := map[string]string{"c2": "about taxes"}
	be := newBackend()
	m := New(Options{Backend: be, Now: func() time.Time { return time.Unix(1000, 0) },
		LoadDraft: func(k string) string { return saved[k] },
		SaveDraft: func(k, text string) {
			if saved[k] = text; text == "" {
				delete(saved, k)
			}
		}})
	d := &driver{t: t, m: m, be: be}
	d.send(tea.WindowSizeMsg{Width: 80, Height: 30})
	d.open()
	d.typeText("to Ada")
	d.send(d.m.openChat("b1", "c2"))
	if saved["c1"] != "to Ada" || d.m.ta.Value() != "about taxes" {
		t.Fatalf("saved %v, composer %q", saved, d.m.ta.Value())
	}
	d.send(d.m.openChat("b1", "c1"))
	if d.m.ta.Value() != "to Ada" {
		t.Errorf("back in c1: %q", d.m.ta.Value())
	}
	// The debounce writes while typing; an older tick does nothing.
	d.typeText("!")
	d.send(draftTickMsg{id: d.m.draftID - 1})
	if saved["c1"] != "to Ada" {
		t.Error("a stale tick must not write")
	}
	d.send(draftTickMsg{id: d.m.draftID})
	if saved["c1"] != "to Ada!" {
		t.Errorf("saved %q", saved["c1"])
	}
	// /new files nothing of the command itself; a new chat has its own draft.
	d.command("/new")
	if saved["c1"] != "" || d.m.ta.Value() != "" {
		t.Errorf("after /new: %v, %q", saved, d.m.ta.Value())
	}
	d.typeText("first")
	d.send(draftTickMsg{id: d.m.draftID})
	if saved["new:b1"] != "first" {
		t.Errorf("a bot's new chat has its own draft: %v", saved)
	}
	d.key("enter")
	if _, ok := saved["new:b1"]; ok || d.m.draftKey != "new-chat" {
		t.Errorf("sent: %v, key %q", saved, d.m.draftKey)
	}
	// Quitting writes what the debounce has not yet.
	d.typeText("unsent")
	d.key("ctrl+c")
	d.key("ctrl+c")
	if saved["new-chat"] != "unsent" {
		t.Errorf("on quit: %v", saved)
	}
}

// ---- 5: follow-up ----

func TestFollowUpIsSentWithCtrlLAndLater(t *testing.T) {
	d := newDriver(t, 100)
	d.open()
	d.event(6, `{"type":"agent_start"}`)
	d.typeText("and then the tests")
	d.key("ctrl+l")
	d.command("/later commit it")
	d.typeText("steer")
	d.key("enter")
	if !waitFor(func() bool { return d.be.conn.promptCount() == 3 }) {
		t.Fatalf("prompts = %+v", d.be.conn.prompts)
	}
	got := d.be.conn.prompts
	if !got[0].followUp || got[0].text != "and then the tests" || !got[1].followUp || got[1].text != "commit it" || got[2].followUp {
		t.Fatalf("prompts = %+v", got)
	}
	d.feed(`{"type":"ack","client_id":"` + got[0].id + `","disposition":"queued"}`)
	d.feed(`{"type":"ack","client_id":"` + got[2].id + `","disposition":"queued"}`)
	d.wantView(textQueuedLater, textQueued)
	d.key("?")
	d.wantView("Ctrl-L or /later <text>")
	d.key("esc")
	d.command("/later")
	d.wantView("usage: /later <text>")
}
