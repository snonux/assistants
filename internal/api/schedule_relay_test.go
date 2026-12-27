package api

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"git.buetow.org/assistants/internal/replica"
	"git.buetow.org/assistants/internal/schedules"
)

func TestPeerRunNow(t *testing.T) {
	a, b, pair := fullPair(t)
	a.server.Schedules = schedules.NewScheduler(a.server.Schedules.Store, schedules.Deps{
		Run: func(_ context.Context, _, _, prompt, _, _ string, _ func(string)) (string, error) {
			if prompt != "news" {
				t.Errorf("unexpected prompt %q", prompt)
			}
			return "", nil
		},
	}, time.Minute)
	bot := b.bot("News").ID
	base := "/api/bots/" + bot + "/schedules"
	var task schedules.Schedule
	body := map[string]any{"prompt": "news", "rule": map[string]any{"kind": "daily", "time": "07:30"}, "enabled": false}
	if code := b.do("POST", base, body, &task); code != 201 {
		t.Fatal(code)
	}
	path := base + "/" + task.ID + "/run"
	var fault struct{ Code string }
	if code := b.do("POST", path, nil, &fault); code != 503 {
		t.Fatal(code)
	}
	b.server.ScheduleRelay = a.server.CoordinateSchedule
	if code := b.do("POST", path, nil, &fault); code != 412 || fault.Code != "conflict" {
		t.Fatal(code, fault)
	}
	syncNow(t, pair)
	if code := b.do("POST", path, nil, &task); code != 202 || !task.Running {
		t.Fatal(code, task)
	}
	if code := b.do("POST", path, nil, &fault); code != 409 || fault.Code != "busy" {
		t.Fatal(code, fault)
	}
	if !a.server.Schedules.Shown(task)[0].Running || b.server.Schedules.Shown(task)[0].Running {
		t.Fatal("wrong execution owner")
	}
	// Start the worker only after checking the queued state.
	a.server.Schedules.Start(t.Context(), time.Hour)
	for end := time.Now().Add(5 * time.Second); a.server.Schedules.Shown(task)[0].Running; {
		if time.Now().After(end) {
			t.Fatal("coordinator did not finish")
		}
		time.Sleep(time.Millisecond)
	}
	if code := b.do("POST", path, nil, &fault); code != 412 {
		t.Fatal("replayed before sync", code)
	}
	checkPeerResult(t, b, base, true)
	syncNow(t, pair)
	checkPeerResult(t, b, base, false)
	b.server.ScheduleRelay = func(context.Context, string, string, json.RawMessage) (string, error) { return "", replica.ErrOffline }
	if code := b.do("POST", path, nil, &fault); code != 503 {
		t.Fatal(code)
	}
	checkPeerResult(t, b, base, false)
}

func checkPeerResult(t *testing.T, b *env, base string, pending bool) {
	t.Helper()
	var list struct{ Schedules []schedules.Schedule }
	if code := b.do("GET", base, nil, &list); code != 200 || len(list.Schedules) != 1 {
		t.Fatal(code, list)
	}
	s := list.Schedules[0]
	if s.Running != pending || s.Enabled || s.NextRun != nil || (s.LastRun == nil) != pending {
		t.Fatal(s)
	}
	if !pending && s.LastRun.Status != schedules.OK {
		t.Fatal(s.LastRun)
	}
}
