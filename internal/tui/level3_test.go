package tui

import (
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"git.buetow.org/assistants/internal/client"
	"git.buetow.org/assistants/internal/sessions"
)

// Tests of what API level 3 added to the terminal: scheduled tasks,
// pictures from a prompt, the files an answer wrote.

// level3 makes the fake server one of level 3 that makes pictures.
func (d *driver) level3() {
	info := &client.Info{API: 3, Shares: true, Timezone: "Europe/Sofia"}
	info.Images.Enabled, info.Images.Used, info.Images.Limit = true, 3, 20
	info.Usage.Images, info.Limits.Images = 3, 20
	d.send(infoMsg{info: info})
}

func morningNews() client.Schedule {
	next := time.Date(2026, 12, 20, 5, 30, 0, 0, time.UTC) // 07:30 in Sofia
	return client.Schedule{ID: "s1", Bot: "b1", BotName: "Ada", Title: "Morning news", Prompt: "What happened overnight? Five headlines.",
		Rule: client.Rule{Kind: "daily", Time: "07:30"}, Summary: "Daily at 07:30", Enabled: true, Keep: 30, NextRun: &next,
		LastRun: &client.ScheduleRun{At: time.Date(2026, 12, 19, 5, 30, 2, 0, time.UTC), Status: "failed", Error: "The model's request failed."}}
}

func TestSchedulesListShowsTheServersWordsAndZone(t *testing.T) {
	d := newDriver(t, 130)
	d.open()
	d.level3()
	d.be.schedules = []client.Schedule{morningNews(), {ID: "s2", Bot: "b2", BotName: "Grace", Prompt: "Tidy up", Summary: "Every 6 hours", DisabledBy: "failures", Failures: 3}}
	d.command("/schedules")
	// Ada's only; the next run as the clock in the server's zone shows it.
	d.wantView("Scheduled tasks of Ada · times in Europe/Sofia", "✓ Morning news", "Daily at 07:30", "next Sun 20 Dec 07:30", "last failed Sat 19 Dec 07:30",
		"Asks: What happened overnight?", "Last run: The model's request failed.", "r run now")
	d.wantNotView("Tidy up")
	d.key("esc")
	d.command("/schedules all")
	d.wantView("Scheduled tasks of all bots", "Ada / Morning news", "Grace / Tidy up", "off after 3 failed runs")
	d.key("esc")
	d.command("/schedules nonsense")
	d.wantView("usage: /schedules [all]")
}

func TestSchedulesNeedLevel3(t *testing.T) {
	d := newDriver(t, 130)
	d.open()
	d.level2()
	for _, cmd := range []string{"/schedules", "/view"} {
		d.command(cmd)
		d.wantView("The server is too old for this (it needs assistants 0.4.1 or newer).")
	}
	if d.be.called("schedules") {
		t.Errorf("an old server is not asked: %v", d.be.calls)
	}
}

func TestSchedulesToggleDeleteAndOpenResult(t *testing.T) {
	d := newDriver(t, 130)
	d.open()
	d.level3()
	s := morningNews()
	s.LastRun = &client.ScheduleRun{At: time.Unix(900, 0), Status: "ok", Chat: "c2"}
	d.be.schedules = []client.Schedule{s}
	d.command("/schedules")
	d.key(" ")
	if len(d.be.schedUpdates) != 1 || d.be.schedUpdates[0]["enabled"] != false {
		t.Fatalf("space switches it off: %v", d.be.schedUpdates)
	}
	d.wantView("Scheduled tasks of Ada")
	d.wantNotView("✓ Morning news")
	d.key("o") // the chat the last run made
	if d.m.chatID != "c2" || d.m.mode != modeChat {
		t.Errorf("o opens the result: chat %q mode %v", d.m.chatID, d.m.mode)
	}
	d.command("/schedules")
	d.key("d")
	d.wantView("Delete the task Morning news?", "The chats its runs made stay.")
	d.key("n")
	if d.be.called("schedule delete") {
		t.Fatal("any other key keeps the task")
	}
	d.command("/schedules")
	d.key("d")
	d.key("y")
	if !d.be.called("schedule delete s1") {
		t.Errorf("deleted: %v", d.be.calls)
	}
	d.wantView("Nothing is scheduled. n makes a task")
}

func TestScheduleRunNowIsWatchedUntilItIsOver(t *testing.T) {
	d := newDriver(t, 130)
	d.open()
	d.level3()
	d.be.schedules = []client.Schedule{morningNews()}
	d.be.runsLeft = 2 // the first two list answers still show it running
	d.command("/schedules")
	d.key("r")
	d.wantView("Started Morning news", "running…")
	if !d.m.sched.watching["s1"] || !d.m.sched.polling {
		t.Fatalf("the run is watched: %+v", d.m.sched)
	}
	d.run(d.m.pollSchedules(d.m.sched)) // the tick the driver dropped
	d.wantView("running…")
	d.run(d.m.pollSchedules(d.m.sched))
	d.wantView("Morning news is done. o opens the result.", "last ok")
	d.wantNotView("running…")
	if len(d.m.sched.watching) != 0 {
		t.Errorf("nothing is watched any more: %v", d.m.sched.watching)
	}
	// Already running: the server's 409 is said in words.
	d.be.failWith = &client.Error{Status: 409, Message: "busy", Code: "busy"}
	d.key("r")
	d.wantView("Morning news is already running or waiting for its turn.")
}

func TestScheduleRunFinishedAfterTheListWasClosed(t *testing.T) {
	d := newDriver(t, 130)
	d.open()
	d.level3()
	d.be.schedules = []client.Schedule{morningNews()}
	d.be.runsLeft = 1
	d.command("/schedules")
	d.key("r")
	d.key("esc")
	d.run(d.m.pollSchedules(d.m.sched))
	if d.m.mode != modeChat {
		t.Fatal("the closed list stays closed")
	}
	d.wantView("Morning news is done: its result is a new chat (Ctrl-K).")
}

func TestScheduleFormMakesANewTask(t *testing.T) {
	d := newDriver(t, 130)
	d.open()
	d.level3()
	d.command("/schedules")
	d.key("n")
	d.wantView("New task for Ada", "needed: what the bot is asked each time", "Create the task")
	d.key("enter") // Title
	d.typeText("Evening")
	d.key("enter")
	d.key("down")
	d.key("enter") // Prompt, one line
	d.wantView("Ctrl-E writes it in $EDITOR")
	d.typeText("What is new?")
	d.key("enter")
	d.key("down")
	d.key("enter") // When: a rule that cannot be read is asked for again, with the reason
	d.typeText("every fortnight")
	d.key("enter")
	d.wantView(`"fortnight" is not understood`, "When does it run? Times are in Europe/Sofia")
	for range "every fortnight" {
		d.key("backspace")
	}
	d.typeText("weekdays mon,wed 7.30")
	d.key("enter")
	d.wantView("weekdays mon,wed 07:30", "Evening", "What is new?")
	if d.be.called("schedule create") {
		t.Fatalf("nothing is sent before the last row: %v", d.be.calls)
	}
	for range 6 {
		d.key("down") // past Model, Thinking, Deep research, Keep and Enabled to: Create the task
	}
	d.key("enter")
	if len(d.be.schedMade) != 1 {
		t.Fatalf("created: %v", d.be.calls)
	}
	got := d.be.schedMade[0]
	if got.Title != "Evening" || got.Prompt != "What is new?" || got.Rule.Kind != "weekdays" || got.Rule.Time != "07:30" ||
		strings.Join(got.Rule.Days, ",") != "mon,wed" || got.Keep != 30 || got.Enabled == nil || !*got.Enabled {
		t.Errorf("the task sent: %+v", got)
	}
	d.wantView("Scheduled tasks of Ada", "✓ Evening", "Created:")
}

func TestScheduleFormNeedsPromptAndRule(t *testing.T) {
	d := newDriver(t, 130)
	d.open()
	d.level3()
	d.command("/schedules")
	d.key("n")
	for range 8 {
		d.key("down")
	}
	d.key("enter")
	d.wantView("The task needs a prompt")
	if len(d.be.schedMade) != 0 {
		t.Error("nothing is created without a prompt")
	}
}

func TestScheduleFormEditsSaveAtOnce(t *testing.T) {
	d := newDriver(t, 130)
	d.open()
	d.level3()
	d.be.schedules = []client.Schedule{morningNews()}
	d.command("/schedules")
	d.key("enter")
	d.wantView("Edit the task Morning news", "daily 07:30", "(Daily at 07:30, Europe/Sofia)", "Run now")
	d.key("down")
	d.fakeEditor(func(string) string { return "Line one\nLine two\n" })
	d.key("enter")  // Prompt
	d.key("ctrl+e") // several lines: in the editor
	if got := d.be.schedUpdates[len(d.be.schedUpdates)-1]["prompt"]; got != "Line one\nLine two" {
		t.Errorf("prompt saved: %q", got)
	}
	d.wantView("Line one  (and 1 more lines)", "Saved.")
	d.key("down")
	d.key("enter") // When
	for range "daily 07:30" {
		d.key("backspace")
	}
	d.typeText("every 6 hours")
	d.key("enter")
	rule, _ := d.be.schedUpdates[len(d.be.schedUpdates)-1]["rule"].(client.Rule)
	if rule.Kind != "hours" || rule.Hours != 6 {
		t.Errorf("rule saved: %+v", d.be.schedUpdates)
	}
	d.wantView("The server's words for every 6 hours")
	d.key("down") // Model
	d.key("down") // Thinking
	d.key("down") // Deep research
	d.key("down")
	d.key("enter") // Keep
	d.key("backspace")
	d.key("backspace")
	d.typeText("900")
	d.key("enter")
	d.wantView("Keep is a number from 1 to 500.", "Edit the task")
	// A refusal of the server leaves the form open under its sentence.
	d.be.failWith = &client.Error{Status: 400, Message: "That time is already past: pick a later one.", Code: "bad_request"}
	d.key("down")
	d.key("enter") // Enabled
	d.wantView("save: That time is already past: pick a later one.", "Edit the task Morning news")
	d.key("esc") // back to the list, not to the chat
	d.wantView("Scheduled tasks of Ada")
}

func TestScheduledChatHasAClockAndSaysItsTask(t *testing.T) {
	d := newDriver(t, 130)
	d.be.chats["b1"] = append(d.be.chats["b1"], client.ChatInfo{Info: sessions.Info{ID: "c3", Name: "Morning news · 19 Dec 07:30", ScheduledBy: "s1"}})
	d.be.schedules = []client.Schedule{morningNews()}
	d.send(botsMsg{bots: d.be.bots, first: true})
	d.level3()
	d.send(tea.KeyMsg{Type: tea.KeyCtrlK})
	d.wantView("Ada / ◷ Morning news · 19 Dec 07:30", "◷ Morning news")
	d.key("esc")
	d.run(d.m.openChat("b1", "c3"))
	d.feed(`{"type":"history","seq":5,"epoch":"e1","running":false,"chat":{"id":"c3","scheduled_by":"s1"},"entries":[
		{"id":"1","type":"message","message":{"role":"user","content":"What happened overnight?"}},
		{"id":"2","type":"message","message":{"role":"assistant","content":[{"type":"text","text":"Not much."}],"stopReason":"stop"}}]}`)
	d.wantView("— From the scheduled task Morning news")
	// A task that is gone leaves the line without a name, and the list
	// is not asked for again.
	d.be.schedules = nil
	d.m.schedTitles = nil
	d.m.schedAsked = nil
	d.run(d.m.openChat("b1", "c3"))
	d.feed(`{"type":"history","seq":5,"epoch":"e1","running":false,"chat":{"id":"c3","scheduled_by":"gone"},"entries":[]}`)
	d.wantView("— From a scheduled task")
	d.wantNotView("From the scheduled task")
}

const writeResult = `{"content":[{"type":"text","text":"ok"}],"details":{"files":[{"path":"bots/b1/research/2026-12-19-heat-pumps.md","name":"2026-12-19-heat-pumps.md"}]}}`

// openResearch opens c1 with an answer whose tools wrote the report
// twice and one other file.
func (d *driver) openResearch() {
	d.t.Helper()
	d.send(botsMsg{bots: d.be.bots, first: true})
	d.level3()
	d.feed(`{"type":"history","seq":5,"epoch":"e1","running":false,"entries":[
		{"id":"1","type":"message","message":{"role":"user","content":"/deepresearch heat pumps"}},
		{"id":"2","type":"message","message":{"role":"assistant","content":[{"type":"toolCall","id":"t1","name":"write","arguments":{"path":"research/2026-12-19-heat-pumps.md"}},{"type":"toolCall","id":"t2","name":"edit","arguments":{"path":"research/2026-12-19-heat-pumps.md"}},{"type":"toolCall","id":"t3","name":"write","arguments":{"path":"list.txt"}}]}},
		{"id":"3","type":"message","message":{"role":"toolResult","toolCallId":"t1","toolName":"write","content":[{"type":"text","text":"ok"}],"details":{"files":[{"path":"bots/b1/research/2026-12-19-heat-pumps.md","name":"2026-12-19-heat-pumps.md"}]}}},
		{"id":"4","type":"message","message":{"role":"toolResult","toolCallId":"t2","toolName":"edit","content":[{"type":"text","text":"ok"}],"details":{"files":[{"path":"bots/b1/research/2026-12-19-heat-pumps.md","name":"2026-12-19-heat-pumps.md"}]}}},
		{"id":"5","type":"message","message":{"role":"toolResult","toolCallId":"t3","toolName":"write","content":[{"type":"text","text":"ok"}],"details":{"files":[{"path":"bots/b1/list.txt","name":"list\u001b[31m.txt"}]}}},
		{"id":"6","type":"message","message":{"role":"assistant","content":[{"type":"text","text":"The report is in research/2026-12-19-heat-pumps.md."}],"stopReason":"stop"}}]}`)
	d.be.homeFiles["bots/b1/research/2026-12-19-heat-pumps.md"] = "# Heat pumps\n\nThey move **heat**.\n\n## Sources\n\n1. https://example.org/a\n"
	d.be.homeFiles["bots/b1/list.txt"] = "one\ntwo \x1b[2Jthree\n"
}

func TestFileChipsUnderTheAnswer(t *testing.T) {
	d := newDriver(t, 130)
	d.openResearch()
	// One chip per distinct path, named inside the bot's own directory.
	d.wantView("▤ research/2026-12-19-heat-pumps.md · /view · /save file", "▤ list.txt · /view · /save file")
	if n := strings.Count(d.view(), "▤ research/2026-12-19-heat-pumps.md"); n != 1 {
		t.Errorf("a file written twice is one chip, got %d", n)
	}
	if files := chatFiles(d.m.tr.Items, false); len(files) != 2 || files[1].Name != "list[31m.txt" {
		t.Errorf("files: %+v", files)
	}
}

func TestFileChipsWaitForTheAnswersEnd(t *testing.T) {
	d := newDriver(t, 130)
	d.open()
	d.level3()
	d.event(6, `{"type":"agent_start"}`)
	d.event(7, `{"type":"tool_execution_start","toolCallId":"t1","toolName":"write","args":{"path":"research/x.md"}}`)
	d.event(8, `{"type":"tool_execution_end","toolCallId":"t1","toolName":"write","result":`+writeResult+`}`)
	d.event(9, `{"type":"message_start","message":{"role":"assistant","content":[]}}`)
	d.event(10, `{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":"Done."}],"stopReason":"stop"}}`)
	d.wantNotView("▤")
	d.event(11, `{"type":"agent_settled"}`)
	d.wantView("Done.", "▤ research/2026-12-19-heat-pumps.md · /view")
}

func TestViewRendersMarkdownAndSaves(t *testing.T) {
	t.Chdir(t.TempDir())
	d := newDriver(t, 130)
	d.openResearch()
	d.command("/view 1")
	// (Without colour, as here, glamour leaves the marks of bold in.)
	d.wantView("▤ research/2026-12-19-heat-pumps.md", "Heat pumps", "They move", "Sources", "s saves it here", "Esc closes")
	d.wantNotView("The report is in", "› Message")
	d.key("s")
	if got, _ := os.ReadFile("2026-12-19-heat-pumps.md"); !strings.HasPrefix(string(got), "# Heat pumps") {
		t.Errorf("saved %q", got)
	}
	d.wantView("Saved ./2026-12-19-heat-pumps.md")
	var shown string
	d.m.execProcess = func(c *exec.Cmd, done func(error) tea.Msg) tea.Cmd {
		data, _ := os.ReadFile(c.Args[len(c.Args)-1])
		shown = string(data)
		return func() tea.Msg { return done(nil) }
	}
	d.key("e")
	if !strings.HasPrefix(shown, "# Heat pumps") {
		t.Errorf("e opens the file in the editor: %q", shown)
	}
	d.key("esc")
	d.wantView("The report is in")
	// A file that is not Markdown goes where /files shows files: the
	// editor, which shows escape sequences as text.
	shown = ""
	d.command("/view") // the last one
	if shown != "one\ntwo \x1b[2Jthree\n" || d.m.viewer != nil {
		t.Errorf("list.txt in the editor: %q", shown)
	}
	d.command("/view 7")
	d.wantView("This chat has files 1 to 2.")
}

func TestSaveFileOfTheChat(t *testing.T) {
	t.Chdir(t.TempDir())
	d := newDriver(t, 130)
	d.openResearch()
	d.command("/save") // no picture here: the last file
	if got, _ := os.ReadFile("list[31m.txt"); string(got) != "one\ntwo \x1b[2Jthree\n" {
		t.Errorf("saved %q", got)
	}
	d.command("/save file 1 report.md")
	if got, _ := os.ReadFile("report.md"); !strings.HasPrefix(string(got), "# Heat pumps") {
		t.Errorf("saved %q", got)
	}
	d.command("/save file 1 report.md")
	d.wantView("report.md is there already")
}

func TestViewWithoutFiles(t *testing.T) {
	d := newDriver(t, 130)
	d.open()
	d.level3()
	d.command("/view")
	d.wantView("No answer in this chat wrote a file.")
}

func TestGenerateImageRowAndStatus(t *testing.T) {
	d := newDriver(t, 130)
	d.open()
	d.level3()
	d.event(6, `{"type":"agent_start"}`)
	d.event(7, `{"type":"tool_execution_start","toolCallId":"t1","toolName":"generate_image","args":{"prompt":"a red bicycle","aspect":"square"}}`)
	d.wantView("Making a picture… 0:00")
	d.event(8, `{"type":"extension_ui_request","id":"u1","method":"setStatus","statusKey":"assistants","statusText":"Making a picture…"}`)
	if n := strings.Count(d.view(), "Making a picture…"); n != 1 {
		t.Errorf("the tool's own status takes the phase's place, shown %d times:\n%s", n, d.view())
	}
	d.event(9, `{"type":"tool_execution_end","toolCallId":"t1","toolName":"generate_image","result":{"content":[{"type":"text","text":"saved"}],"details":{"images":[{"path":"bots/b1/images/2026-12-19-a-red-bicycle.jpg","name":"2026-12-19-a-red-bicycle.jpg"}]}}}`)
	d.event(10, `{"type":"extension_ui_request","id":"u2","method":"setStatus","statusKey":"assistants","statusText":""}`)
	d.wantView("Made a picture", "▣ 2026-12-19-a-red-bicycle.jpg · /open")
	d.wantNotView("Making a picture…", "generate_image")
}

func TestDeepResearchStatusTakesThePhasesPlace(t *testing.T) {
	d := newDriver(t, 130)
	d.open()
	d.event(6, `{"type":"agent_start"}`)
	d.event(7, `{"type":"tool_execution_start","toolCallId":"t1","toolName":"web_fetch","args":{"url":"https://example.org/a"}}`)
	d.event(8, `{"type":"extension_ui_request","id":"u1","method":"setStatus","statusKey":"assistants","statusText":"Reading source 7 of 25: example.org"}`)
	d.wantView("Reading source 7 of 25: example.org 0:00")
	d.wantNotView("Reading a page…")
	d.event(9, `{"type":"tool_execution_start","toolCallId":"t2","toolName":"research_note","args":{"text":"Heat pumps move heat.\nMore."}}`)
	d.wantView("Took a note", "    Heat pumps move heat.", "    More.") // in full while the run goes on
}

func TestUsageAndSidebarCountPictures(t *testing.T) {
	d := newDriver(t, 130)
	d.open()
	d.level3()
	d.wantView("3 of 20 pictures today")
	d.command("/usage")
	d.wantView("3 of 20 pictures.")
	d.level2() // a server that makes none says nothing about them
	d.wantNotView("pictures today")
	if strings.Contains(usageText(d.m.info), "picture") {
		t.Errorf("usage: %s", usageText(d.m.info))
	}
}

func TestBotFormPicturesSwitch(t *testing.T) {
	d := newDriver(t, 130)
	d.open()
	d.level2() // no image model
	d.command("/settings")
	d.wantView("Pictures", "Generate picture", "unavailable: this server makes no pictures")
	for range 6 {
		d.key("down")
	}
	d.key("enter")
	d.wantView("Pictures: this server makes no pictures")
	if len(d.be.patches) != 0 {
		t.Fatal("a switch without effect is not saved")
	}
	d.key("esc")
	d.level3()
	d.command("/settings")
	d.wantNotView("unavailable: this server makes no pictures") // (the role is: this server is at level 3)
	for range 6 {
		d.key("down")
	}
	d.key("enter")
	if lastPatch(d)["images"] != true {
		t.Errorf("patched: %v", d.be.patches)
	}
}

func TestBotFormGeneratePicture(t *testing.T) {
	d := newDriver(t, 130)
	d.open()
	d.level3()
	old := startViewer
	defer func() { startViewer = old }()
	var viewed string
	startViewer = func(file string) error { viewed = file; return nil }
	d.command("/settings")
	for range slices.Index(formRows, "avatar") {
		d.key("down")
	}
	d.key("enter") // Generate picture: the server's suggestion, to change
	d.wantView("Describe Ada's picture", `A profile picture for a personal assistant called "Ada".`)
	if d.be.called("avatar generate") {
		t.Fatal("nothing is made before Enter on the prompt")
	}
	d.typeText(" Blue.")
	d.key("enter")
	d.wantView("A picture for Ada is ready", "Open preview", "Try again", "Use")
	if got := d.be.avatarPrompts; len(got) != 1 || !strings.HasSuffix(got[0], `"Ada". Blue.`) {
		t.Fatalf("prompts: %q", got)
	}
	d.key("enter") // Open preview
	if data, _ := os.ReadFile(viewed); !strings.HasSuffix(viewed, ".png") || string(data) != "\x89PNG preview pv1" {
		t.Errorf("the preview goes to the viewer as a PNG file: %q %q", viewed, data)
	}
	d.wantView("A picture for Ada is ready") // the choice stays open
	d.key("down")
	d.key("down")
	d.key("enter") // Try again: the same prompt, a new preview
	if got := d.be.avatarPrompts; len(got) != 2 || got[1] != got[0] {
		t.Fatalf("prompts: %q", got)
	}
	d.key("down")
	d.key("enter") // Use
	if !d.be.called("avatar use pv2") {
		t.Errorf("the newest preview is used: %v", d.be.calls)
	}
	d.wantView("Ada has a new picture.", "Edit Ada")
	d.m.shutdown()
	if _, err := os.Stat(viewed); !os.IsNotExist(err) {
		t.Error("the preview file is removed at the end")
	}
}

func TestBotFormPreviewThatIsGone(t *testing.T) {
	d := newDriver(t, 130)
	d.open()
	d.level3()
	d.run(d.m.generateAvatar(avatarDraft{bot: "b1", prompt: "x"}))
	d.be.previewGone = true
	d.key("down")
	d.key("enter") // Use
	d.wantView("The preview is gone", "A picture for Ada is ready")
	// The server's own refusal (the day's pictures are used up) is shown as it is.
	d.be.previewGone = false
	d.be.failWith = &client.Error{Status: 429, Message: "The daily limit of 20 pictures is used up.", Code: "image_limit"}
	d.key("down")
	d.key("enter") // Try again
	d.wantView("picture: The daily limit of 20 pictures is used up.")
}

func TestSharesListNamesTheBot(t *testing.T) {
	d := newDriver(t, 130)
	d.open()
	d.level3()
	d.be.shares = []client.Share{{ID: "s1", Path: "/s/s1", Title: "Espresso talk", BotName: "Ada", Messages: 2}, {ID: "s2", Path: "/s/s2", Title: "Old one"}}
	d.command("/shares")
	d.wantView("Ada / Espresso talk", "  Old one")
}
