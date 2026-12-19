package client

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// The times of a schedule list are shown in the server's zone: by its
// name, or, on a machine that does not know the name, by the offset
// the server's own "now" carries.
func TestScheduleListZone(t *testing.T) {
	var list ScheduleList
	if err := json.Unmarshal([]byte(`{"schedules":[],"timezone":"Europe/Sofia","now":"2026-12-19T08:12:00+02:00"}`), &list); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 19, 5, 30, 0, 0, time.UTC)
	if got := at.In(list.Zone()).Format("15:04 MST"); got != "07:30 EET" {
		t.Errorf("by name: %s", got)
	}
	list.Timezone = "Nowhere/Unknown"
	if got := at.In(list.Zone()).Format("15:04"); got != "07:30" {
		t.Errorf("by the offset of now: %s", got)
	}
	if (&ScheduleList{}).Zone() != time.UTC {
		t.Error("nothing known: UTC")
	}
}

func TestFindSchedule(t *testing.T) {
	list := []Schedule{{ID: "a1", Title: "News"}, {ID: "a2", Title: "news"}, {ID: "a3", Title: "Tidy"}, {ID: "a4"}}
	if s, err := FindSchedule(list, "a2"); err != nil || s.ID != "a2" {
		t.Errorf("by id: %v %v", s, err)
	}
	if s, err := FindSchedule(list, "tidy"); err != nil || s.ID != "a3" {
		t.Errorf("by title: %v %v", s, err)
	}
	if _, err := FindSchedule(list, "News"); err == nil {
		t.Error("a title that two tasks have is refused")
	}
	if _, err := FindSchedule(list, ""); err == nil {
		t.Error("the empty word is no task without a title")
	}
}

func TestPicturesText(t *testing.T) {
	var info Info
	if info.PicturesText() != "" {
		t.Error("a server that makes no pictures says nothing")
	}
	info.Images.Enabled, info.Images.Used, info.Images.Limit = true, 3, 20
	if got := info.PicturesText(); got != "3 of 20 pictures" {
		t.Errorf("%q", got)
	}
	info.Images.Used, info.Images.Limit = 1, 0
	if got := info.PicturesText(); got != "1 picture" {
		t.Errorf("%q", got)
	}
}

// The routes and bodies of level 3, as docs/API.md writes them.
func TestLevel3Routes(t *testing.T) {
	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		seen = append(seen, r.Method+" "+r.URL.Path+" "+string(body))
		io.WriteString(w, `{"id":"s1","preview":"pv1","prompt":"p","schedules":[]}`)
	}))
	defer srv.Close()
	c := New(srv.URL, "t")
	off := false
	_, _ = c.Schedules("b 1")
	_, _ = c.AllSchedules()
	_, _ = c.CreateSchedule("b1", NewSchedule{Prompt: "hi", Rule: Rule{Kind: "hours", Hours: 6}, Enabled: &off})
	_, _ = c.UpdateSchedule("b1", "s1", map[string]any{"rule": Rule{Kind: "daily", Time: "07:30"}})
	_ = c.DeleteSchedule("b1", "s1")
	_, _ = c.RunSchedule("b1", "s1")
	_, _ = c.AvatarPrompt("b1")
	_, _ = c.GenerateAvatar("b1", "a fox")
	_, _ = c.AvatarPreview("b1", "pv1")
	_, _ = c.UseAvatar("b1", "pv1")
	want := []string{
		"GET /api/bots/b 1/schedules ",
		"GET /api/schedules ",
		`POST /api/bots/b1/schedules {"prompt":"hi","rule":{"kind":"hours","hours":6},"enabled":false}`,
		`PUT /api/bots/b1/schedules/s1 {"rule":{"kind":"daily","time":"07:30"}}`,
		"DELETE /api/bots/b1/schedules/s1 ",
		"POST /api/bots/b1/schedules/s1/run ",
		"GET /api/bots/b1/avatar/prompt ",
		`POST /api/bots/b1/avatar/generate {"prompt":"a fox"}`,
		"GET /api/bots/b1/avatar/preview/pv1 ",
		`POST /api/bots/b1/avatar/use {"preview":"pv1"}`,
	}
	if len(seen) != len(want) {
		t.Fatalf("requests: %q", seen)
	}
	for i := range want {
		if seen[i] != want[i] {
			t.Errorf("request %d: %q, want %q", i, seen[i], want[i])
		}
	}
}
