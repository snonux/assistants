//go:build e2e

package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"git.buetow.org/assistants/internal/bots"
	"git.buetow.org/assistants/internal/client"
	"git.buetow.org/assistants/internal/sessions"
)

// The checks of API level 3: scheduled tasks, generated pictures, deep
// research. They read the document's shapes with `call`, like the
// level 2 checks.

// homeFile is an entry of details.images or details.files.
type homeFile struct {
	Path string `json:"path"`
	Name string `json:"name"`
}

// toolDetails is what the tools of a run left in their results.
type toolDetails struct {
	Images []homeFile `json:"images"`
	Files  []homeFile `json:"files"`
	// What only the stream shows (talkDetails): the pages web_fetch
	// read, and a status line that stood while the model wrote.
	Fetched  []string `json:"-"`
	Standing string   `json:"-"`
}

// talkDetails is talk that also gathers the details of the tool
// results, as they arrive in the stream.
func talkDetails(t *testing.T, c *client.Client, botID, chatID, prompt string, wait time.Duration) (run, toolDetails, []string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), wait)
	defer cancel()
	s, err := c.Stream(ctx, botID, chatID, 0, "")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	go func() { <-ctx.Done(); s.Close() }()
	var r run
	var all toolDetails
	var status []string
	standing := "" // the status line of the bots' tools, as a client would show it now
	for {
		rec, err := s.Next()
		if err != nil {
			t.Fatalf("stream: %v (tools so far: %v, text: %q)", err, r.tools, r.text)
		}
		if rec.Type == "history" || rec.Type == "resumed" {
			if _, err := s.Prompt(prompt, nil); err != nil {
				t.Fatal(err)
			}
			continue
		}
		var ev struct {
			Type, ToolName, StatusKey, StatusText, Method string
			Aborted, IsError                              bool
			AssistantMessageEvent                         struct{ Type, Delta string }
			Result                                        struct {
				Details struct {
					toolDetails
					URL    string
					Source int // deep research: the page's number among the sources
				}
			}
		}
		_ = json.Unmarshal(rec.Event, &ev)
		switch {
		case rec.Type == "error":
			r.errText = rec.Message
			return r, all, status
		case ev.Type == "message_update" && ev.AssistantMessageEvent.Type == "text_delta":
			r.text += ev.AssistantMessageEvent.Delta
			if standing != "" {
				all.Standing = standing
			}
		case ev.Type == "tool_execution_start":
			r.tools = append(r.tools, ev.ToolName)
		case ev.Type == "tool_execution_end":
			all.Images = append(all.Images, ev.Result.Details.Images...)
			all.Files = append(all.Files, ev.Result.Details.Files...)
			if ev.ToolName == "web_fetch" && !ev.IsError && ev.Result.Details.Source > 0 && !slices.Contains(all.Fetched, ev.Result.Details.URL) {
				all.Fetched = append(all.Fetched, ev.Result.Details.URL)
			}
			if standing != "" {
				t.Errorf("the status %q stands after %s ended", standing, ev.ToolName)
			}
		case ev.Type == "extension_ui_request" && ev.Method == "setStatus" && ev.StatusKey == "assistants":
			// Without a text the line is cleared.
			if standing = ev.StatusText; standing != "" {
				status = append(status, ev.StatusText)
			}
		case ev.Type == "extension_ui_request" && ev.Method == "setStatus" && ev.StatusText != "":
			status = append(status, ev.StatusText)
		case ev.Type == "agent_settled":
			r.aborted = ev.Aborted
			return r, all, status
		}
	}
}

// historyDetails gathers the same from a chat's history.
func historyDetails(t *testing.T, botID, chatID string) toolDetails {
	t.Helper()
	var hist struct {
		Entries []struct {
			Message struct {
				Role    string
				Details toolDetails
			}
		}
	}
	call(t, "GET", "/api/bots/"+botID+"/chats/"+chatID+"/messages", nil, &hist)
	var all toolDetails
	for _, e := range hist.Entries {
		if e.Message.Role == "toolResult" {
			all.Images = append(all.Images, e.Message.Details.Images...)
			all.Files = append(all.Files, e.Message.Details.Files...)
		}
	}
	return all
}

// e2eModels are the models a check runs with: E2E_MODELS (comma
// separated) when set, else the one model of the suite. The tools must
// be easy enough for the small models, so the checks that decide that
// are run with each of them (see docs/design.md).
func e2eModels() []string {
	if list := os.Getenv("E2E_MODELS"); list != "" {
		return strings.Split(list, ",")
	}
	return []string{model}
}

// botWith creates a bot from a profile and trashes it afterwards.
func botWith(t *testing.T, c *client.Client, b bots.Bot) *bots.Bot {
	t.Helper()
	b.Name = fmt.Sprintf("e2e %s %d", b.Name, time.Now().UnixNano()%100000)
	made, err := c.CreateBot(b)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.DeleteBot(made.ID) })
	return made
}

// A "once" schedule a few seconds ahead answers into a new chat that is
// unread and says which schedule made it.
func TestScheduleOnce(t *testing.T) {
	c := connect(t)
	bot := newBot(t, c, "schedule", false)
	base := "/api/bots/" + bot.ID + "/schedules"
	type schedule struct {
		ID, Summary string
		Enabled     bool
		Running     bool
		DisabledBy  string                                `json:"disabled_by"`
		NextRun     *time.Time                            `json:"next_run"`
		LastRun     *struct{ Status, Chat, Error string } `json:"last_run"`
	}
	var made schedule
	at := time.Now().Add(4 * time.Second).Format(time.RFC3339)
	code, body := call(t, "POST", base, map[string]any{
		"title": "Ping", "prompt": "Reply with exactly: pong", "rule": map[string]any{"kind": "once", "at": at},
	}, &made)
	if code != 201 || !made.Enabled || made.NextRun == nil || !strings.HasPrefix(made.Summary, "Once on ") {
		t.Fatalf("create: %d %s", code, body)
	}
	deadline := time.Now().Add(3 * time.Minute)
	for {
		// Decoded into a fresh value each time: a field that is absent
		// now (next_run) must not keep what an earlier answer had.
		var list struct {
			Schedules []schedule
			Timezone  string
		}
		call(t, "GET", base, nil, &list)
		if len(list.Schedules) != 1 || list.Timezone == "" {
			t.Fatalf("list: %+v", list)
		}
		if s := list.Schedules[0]; s.LastRun != nil && !s.Running {
			made = s
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the schedule did not run: %+v", list.Schedules[0])
		}
		time.Sleep(2 * time.Second)
	}
	if made.LastRun.Status != "ok" || made.LastRun.Chat == "" || made.Enabled || made.DisabledBy != "done" || made.NextRun != nil {
		t.Fatalf("after the run: %+v %+v", made, made.LastRun)
	}
	var chats struct {
		Chats []struct {
			ID, Name    string
			Unread      bool
			ScheduledBy string `json:"scheduled_by"`
			LastPreview string `json:"last_preview"`
		}
	}
	call(t, "GET", "/api/bots/"+bot.ID+"/chats", nil, &chats)
	if len(chats.Chats) != 1 {
		t.Fatalf("%d chats, want the one of the run", len(chats.Chats))
	}
	got := chats.Chats[0]
	if got.ID != made.LastRun.Chat || got.ScheduledBy != made.ID || !got.Unread || !strings.HasPrefix(got.Name, "Ping · ") {
		t.Errorf("the run's chat: %+v", got)
	}
	wantContains(t, "the answer", got.LastPreview, "pong")
	var unread struct{ Chats []struct{ Chat string } }
	call(t, "GET", "/api/unread", nil, &unread)
	found := false
	for _, u := range unread.Chats {
		found = found || u.Chat == got.ID
	}
	if !found {
		t.Error("the run's chat is not in /api/unread")
	}
	if code, _ := call(t, "DELETE", base+"/"+made.ID, nil, nil); code != 200 {
		t.Errorf("delete: %d", code)
	}
}

// A bot that may make pictures makes one when asked: the tool is
// called, the file is in its home, and details.images names it in the
// stream and in the history. Costs one picture per model.
func TestGenerateImage(t *testing.T) {
	c := connect(t)
	var info struct {
		Images struct {
			Enabled     bool
			Used, Limit int64
		}
	}
	call(t, "GET", "/api/info", nil, &info)
	if !info.Images.Enabled {
		t.Skip("this server makes no pictures")
	}
	if info.Images.Limit > 0 && info.Images.Used+int64(len(e2eModels())) > info.Images.Limit {
		t.Skip("the day's pictures are used up")
	}
	for _, m := range e2eModels() {
		t.Run(m, func(t *testing.T) {
			bot := botWith(t, c, bots.Bot{Name: "painter", Model: m, Images: true, Persona: "You are a helpful assistant."})
			chat, err := c.CreateChat(bot.ID)
			if err != nil {
				t.Fatal(err)
			}
			r, details, _ := talkDetails(t, c, bot.ID, chat.ID, "generate a picture of a red bicycle", 4*time.Minute)
			if strings.Join(r.tools, " ") != "generate_image" {
				t.Errorf("tools called: %v (want generate_image, once)", r.tools)
			}
			if len(details.Images) != 1 {
				t.Fatalf("details.images in the stream: %+v (answer: %q, error: %q)", details.Images, r.text, r.errText)
			}
			img := details.Images[0]
			if !strings.HasPrefix(img.Path, "bots/"+bot.ID+"/images/") || !strings.HasSuffix(img.Path, ".jpg") || !strings.Contains(img.Path, "bicycle") {
				t.Errorf("path = %q", img.Path)
			}
			data, ext, err := c.InlineImage(img.Path)
			if err != nil || ext != ".jpg" || len(data) < 10_000 || len(data) > 3<<20 {
				t.Errorf("the picture through /api/files: %d bytes, %q, %v", len(data), ext, err)
			}
			if hist := historyDetails(t, bot.ID, chat.ID); len(hist.Images) != 1 || hist.Images[0] != img {
				t.Errorf("details.images in the history: %+v", hist.Images)
			}
			if strings.Contains(r.text, img.Path) || strings.TrimSpace(r.text) == "" {
				t.Errorf("the answer should describe the picture and not repeat its path: %q", r.text)
			}
			t.Logf("%s answered: %s", m, r.text)
		})
	}
	var after struct{ Images struct{ Used int64 } }
	call(t, "GET", "/api/info", nil, &after)
	if after.Images.Used <= info.Images.Used {
		t.Errorf("pictures today: %d before, %d after", info.Images.Used, after.Images.Used)
	}
}

// A bot whose profile does not allow pictures has no tool for them.
func TestNoImageToolWithoutTheSwitch(t *testing.T) {
	c := connect(t)
	bot := newBot(t, c, "nopainter", false)
	r, _ := ask(t, c, bot.ID, "List the names of all tools you can call, one per line. Just the names.")
	if strings.Contains(r.text, "generate_image") {
		t.Errorf("the bot names the tool: %q", r.text)
	}
	out := shell(t, c, bot.ID, `env | grep -c '^ASSISTANTS_IMAGES=' ; echo done`)
	if !strings.HasPrefix(strings.TrimSpace(out), "0") {
		t.Errorf("ASSISTANTS_IMAGES is set for a bot without the switch: %q", out)
	}
}

// Deep research: the procedure is followed and ends with a report that
// rests on pages that were read (E2E_DEEP_PAGES, 3 unless the cap is
// under 6; a run started with --depth N asks for N, held to half the
// cap), lists exactly those as its sources and has a chip to open
// it. Slow and it searches the web for real, so it runs only when
// asked for (E2E_DEEP=1), with each of E2E_MODELS. Start the server
// with a small ASSISTANTS_RESEARCH_SOURCES (8) for it.
func TestDeepResearch(t *testing.T) {
	if os.Getenv("E2E_DEEP") == "" {
		t.Skip("set E2E_DEEP=1 to run the deep research check")
	}
	c := connect(t)
	for _, m := range e2eModels() {
		t.Run(m, func(t *testing.T) {
			bot := botWith(t, c, bots.Bot{Name: "researcher", Model: m, Web: true, Skills: []string{"research"}, Persona: "You are a careful research assistant."})
			chat, err := c.CreateChat(bot.ID)
			if err != nil {
				t.Fatal(err)
			}
			question := env("E2E_DEEP_QUESTION", "How tall is the Eiffel Tower and when was it built?")
			r, details, status := talkDetails(t, c, bot.ID, chat.ID, "/deepresearch "+question, 15*time.Minute)
			t.Logf("tools: %v", r.tools)
			t.Logf("status lines: %v", status)
			t.Logf("answer: %s", r.text)
			checkResearch(t, c, bot.ID, r, details, status)
			// The history says what was typed, not the template's text.
			if users := userEntries(t, c, bot.ID, chat.ID); len(users) == 0 || sessions.Text(users[0].Message) != "/deepresearch "+question {
				t.Errorf("the question in the history: %d user messages, first %q", len(users), sessions.Text(users[0].Message))
			}
		})
	}
}

var sourceLine = regexp.MustCompile(`(?m)^(\d+)\. \[[^\n]*\]\((\S+)\)$`)

// checkSources: enough pages were read, the report ends with a Sources
// section that lists exactly them, in order, and no status line stood
// while the model wrote.
func checkSources(t *testing.T, report string, details toolDetails) {
	t.Helper()
	need, _ := strconv.Atoi(env("E2E_DEEP_PAGES", "3"))
	if len(details.Fetched) < need {
		t.Errorf("%d pages were read, want at least %d: %v", len(details.Fetched), need, details.Fetched)
	}
	_, section, found := strings.Cut(report, "\n## Sources\n")
	if !found {
		t.Fatalf("the report has no Sources section:\n%s", report)
	}
	var listed []string
	for i, m := range sourceLine.FindAllStringSubmatch(section, -1) {
		if m[1] != strconv.Itoa(i+1) {
			t.Errorf("source %d is numbered %s", i+1, m[1])
		}
		listed = append(listed, m[2])
	}
	if !slices.Equal(listed, details.Fetched) {
		t.Errorf("the sources are not the pages read:\nlisted: %v\nread:   %v", listed, details.Fetched)
	}
	if details.Standing != "" {
		t.Errorf("the status %q stood while the model wrote", details.Standing)
	}
}

// checkResearch looks at what a deep research run left behind.
func checkResearch(t *testing.T, c *client.Client, botID string, r run, details toolDetails, status []string) {
	t.Helper()
	count := map[string]int{}
	for _, tool := range r.tools {
		count[tool]++
	}
	if count["web_search"] == 0 || count["web_fetch"] == 0 || count["research_note"] == 0 || count["write"] == 0 {
		t.Errorf("the steps were not all taken: %v", count)
	}
	var report *homeFile
	for i, f := range details.Files {
		if strings.HasPrefix(f.Path, "bots/"+botID+"/research/") && !strings.HasSuffix(f.Path, "-notes.md") {
			report = &details.Files[i]
		}
	}
	if report == nil {
		t.Fatalf("no report in details.files: %+v", details.Files)
	}
	text, err := c.File(report.Path)
	if err != nil {
		t.Fatalf("the report %s: %v", report.Path, err)
	}
	if len(text) < 400 {
		t.Errorf("the report is too short:\n%s", text)
	}
	checkSources(t, string(text), details)
	if !strings.Contains(r.text, report.Name) {
		t.Errorf("the summary does not name the report %s: %q", report.Name, r.text)
	}
	if len(status) == 0 || !strings.Contains(strings.Join(status, "\n"), " of ") {
		t.Errorf("no progress in the status line: %v", status)
	}
	dir, _, err := c.Browse("bots/" + botID + "/research")
	if err != nil || dir == nil {
		t.Fatalf("the research directory: %v", err)
	}
	notes := false
	for _, e := range dir.Entries {
		notes = notes || strings.HasSuffix(e.Name, "-notes.md")
	}
	if !notes {
		t.Errorf("no notes file in research/: %+v", dir.Entries)
	}
	t.Logf("report %s:\n%s", report.Path, text)
}
