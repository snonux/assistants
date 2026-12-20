package cli

import (
	"strings"
	"testing"
	"time"

	"git.buetow.org/assistants/internal/client"
)

func level7Schedules(t *testing.T) *level3Server {
	s := newLevel3Server(t)
	s.api = 7
	return s
}

func TestSchedulesAddAndEditThinking(t *testing.T) {
	s := level7Schedules(t)
	if _, errOut, code := run("schedules", "add", "Ada", "--rule", "daily 07:30", "--thinking", "off", "news"); code != 0 || s.bodies["create"]["thinking"] != "off" {
		t.Fatalf("add with off: %q (%d) %v", errOut, code, s.bodies["create"])
	}
	run("schedules", "add", "Ada", "--rule", "daily 07:30", "news")
	if _, has := s.bodies["create"]["thinking"]; has {
		t.Errorf("add without --thinking sent one: %v", s.bodies["create"])
	}
	for typed, want := range map[string]string{"low": "low", "off": "off", "": "", "default": ""} {
		if _, errOut, code := run("schedules", "edit", "Ada", "s1", "--thinking", typed); code != 0 {
			t.Fatalf("edit --thinking %q: %q (%d)", typed, errOut, code)
		}
		b := s.bodies["update s1"]
		if got, has := b["thinking"]; !has || got != want || len(b) != 1 {
			t.Errorf("edit --thinking %q sent %v", typed, b)
		}
	}
}

// A server before level 7 would take the task and drop the thinking
// level: the command says so instead of sending it.
func TestSchedulesThinkingNeedsLevel7(t *testing.T) {
	s := newLevel3Server(t)
	s.api = 6
	for _, args := range [][]string{
		{"schedules", "add", "Ada", "--rule", "daily 07:30", "--thinking", "high", "news"},
		{"schedules", "edit", "Ada", "s1", "--thinking", "off"},
	} {
		if _, errOut, code := run(args...); code != exitError || !strings.Contains(errOut, "too old") {
			t.Errorf("%v: %q (%d)", args, errOut, code)
		}
	}
	if len(s.bodies) != 0 {
		t.Errorf("an old server was sent something: %v", s.bodies)
	}
	if _, errOut, code := run("schedules", "edit", "Ada", "s1", "--title", "T"); code != 0 || s.bodies["update s1"]["title"] != "T" {
		t.Errorf("edit of the title on level 6: %q (%d)", errOut, code)
	}
}

func TestScheduleRowNamesItsThinking(t *testing.T) {
	row := scheduleRow(client.Schedule{ID: "s1", BotName: "Ada", Enabled: true, Summary: "Daily at 07:30", Title: "News", Thinking: "off"}, time.UTC)
	if !strings.HasSuffix(row, "News  thinking off") {
		t.Errorf("row: %q", row)
	}
	plain := scheduleRow(client.Schedule{ID: "s1", BotName: "Ada", Enabled: true, Summary: "Daily at 07:30", Title: "News"}, time.UTC)
	if strings.Contains(plain, "thinking") {
		t.Errorf("a row without a level names one: %q", plain)
	}
}

func TestSchedulesDeepResearch(t *testing.T) {
	s := level7Schedules(t)
	if _, msg, code := run("schedules", "add", "Ada", "--rule", "daily 07:30", "--deepresearch", "/deepresearch news"); code != 0 || s.bodies["create"]["prompt"] != "/deepresearch news" {
		t.Fatal(msg, s.bodies)
	}
	if _, msg, code := run("schedules", "edit", "Ada", "s1", "--deepresearch", "--thinking", "high"); code != 0 {
		t.Fatal(msg)
	}
	if got := s.bodies["update s1"]; len(got) != 2 || got["prompt"] != "/deepresearch What happened overnight?" || got["thinking"] != "high" {
		t.Fatal(got)
	}
	if _, msg, code := run("schedules", "edit", "Ada", "s1", "--deepresearch=false", "--prompt", "/deepresearch news"); code != 0 || s.bodies["update s1"]["prompt"] != "news" {
		t.Fatal(msg, s.bodies)
	}
}
