package cli

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/snonux/assistants/internal/client"
)

// level5Schedules makes the fake server one of level 5 that also has
// the history of a schedule's runs.
func level5Schedules(t *testing.T) *level3Server {
	s := newLevel3Server(t)
	s.api = 5
	routes := s.srv.Config.Handler
	s.srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" && strings.HasSuffix(r.URL.Path, "/schedules/s1/runs") {
			io.WriteString(w, `{"runs":[
			 {"at":"2026-12-19T05:30:02Z","finished":"2026-12-19T05:30:43Z","status":"ok","model":"p/kimi","chat":"chat-7"},
			 {"at":"2026-12-18T05:30:02Z","finished":"2026-12-18T05:30:02Z","status":"failed","model":"p/gone","error":"The model p/gone this task is set to cannot be used."},
			 {"at":"2026-12-17T05:30:02Z","finished":"2026-12-17T05:32:07Z","status":"ok","model":"p/m","chat_deleted":true}],"max":50}`)
			return
		}
		routes.ServeHTTP(w, r)
	})
	return s
}

func TestSchedulesAddAndEditModel(t *testing.T) {
	s := level5Schedules(t)
	if _, errOut, code := run("schedules", "add", "Ada", "--rule", "daily 07:30", "--model", "p/kimi", "news"); code != 0 || s.bodies["create"]["model"] != "p/kimi" {
		t.Fatalf("add with a model: %q (%d) %v", errOut, code, s.bodies["create"])
	}
	run("schedules", "add", "Ada", "--rule", "daily 07:30", "news")
	if _, has := s.bodies["create"]["model"]; has {
		t.Errorf("add without --model sent one: %v", s.bodies["create"])
	}
	// Only what is named changes; "" and "default" go back to the bot's model.
	for typed, want := range map[string]string{"p/kimi": "p/kimi", "": "", "default": ""} {
		if _, errOut, code := run("schedules", "edit", "Ada", "s1", "--model", typed); code != 0 {
			t.Fatalf("edit --model %q: %q (%d)", typed, errOut, code)
		}
		b := s.bodies["update s1"]
		if got, has := b["model"]; !has || got != want || len(b) != 1 {
			t.Errorf("edit --model %q sent %v", typed, b)
		}
	}
	out, errOut, code := run("schedules", "edit", "Ada", "Morning news", "--title", "News", "--rule", "every 6h", "--keep", "7", "--prompt", "What now?")
	b := s.bodies["update s1"]
	if code != 0 || b["title"] != "News" || b["keep"] != 7.0 || b["prompt"] != "What now?" || b["rule"].(map[string]any)["kind"] != "hours" || len(b) != 4 {
		t.Errorf("edit: %q %q (%d) %v", out, errOut, code, b)
	}
	if _, errOut, code := run("schedules", "edit", "Ada", "s1"); code == 0 || !strings.Contains(errOut, "nothing to change") {
		t.Errorf("edit without a change: %q (%d)", errOut, code)
	}
}

// A server before level 5 would take the task and drop the model: the
// command says so instead of sending it.
func TestSchedulesModelNeedsLevel5(t *testing.T) {
	s := newLevel3Server(t)
	s.api = 4
	for _, args := range [][]string{
		{"schedules", "add", "Ada", "--rule", "daily 07:30", "--model", "p/kimi", "news"},
		{"schedules", "edit", "Ada", "s1", "--model", "p/kimi"},
		{"schedules", "runs", "Ada", "s1"},
	} {
		if _, errOut, code := run(args...); code != exitError || !strings.Contains(errOut, "0.4.4 or newer") {
			t.Errorf("%v: %q (%d)", args, errOut, code)
		}
	}
	if len(s.bodies) != 0 {
		t.Errorf("an old server was sent something: %v", s.bodies)
	}
	// Without a model the commands work as before.
	if _, errOut, code := run("schedules", "edit", "Ada", "s1", "--title", "T"); code != 0 || s.bodies["update s1"]["title"] != "T" {
		t.Errorf("edit of the title on level 4: %q (%d)", errOut, code)
	}
}

func TestSchedulesRunsAndModelInTheList(t *testing.T) {
	level5Schedules(t)
	out, errOut, code := run("schedules", "runs", "Ada", "s1")
	if code != 0 {
		t.Fatalf("%q (%d)", errOut, code)
	}
	for _, want := range []string{
		"2026-12-19 07:30 EET  ok       p/kimi  41s  chat-7",
		"2026-12-18 07:30 EET  failed   p/gone  0s  -  The model p/gone this task is set to cannot be used.",
		"2026-12-17 07:30 EET  ok       p/m  2m5s  (chat deleted)",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("runs lack %q:\n%s", want, out)
		}
	}
	if out, _, _ := run("schedules", "runs", "Ada", "s1", "--json"); !strings.Contains(out, `"chat_deleted": true`) {
		t.Errorf("json: %s", out)
	}
	// The list names a model only where a task has its own.
	if out, _, _ := run("schedules", "Ada"); strings.Contains(out, "model") {
		t.Errorf("a list without models names one:\n%s", out)
	}
}

func TestScheduleRowNamesItsModel(t *testing.T) {
	row := scheduleRow(client.Schedule{ID: "s1", BotName: "Ada", Enabled: true, Summary: "Daily at 07:30", Title: "News", Model: "p/kimi"}, time.UTC)
	if !strings.HasSuffix(row, "News  model p/kimi") {
		t.Errorf("row: %q", row)
	}
}
