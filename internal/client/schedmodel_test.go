package client

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestTaskModelWords(t *testing.T) {
	for typed, want := range map[string]string{"": "", " default ": "", "Bot": "", "none": "", "ollama-cloud/kimi": "ollama-cloud/kimi"} {
		if got := TaskModel(typed); got != want {
			t.Errorf("TaskModel(%q) = %q, want %q", typed, got, want)
		}
	}
	models := []Model{{ID: "p/kimi", Name: "Kimi K3"}}
	if got := DefaultModelLabel(models, "p/kimi"); got != "Bot's default (currently Kimi K3)" {
		t.Errorf("label: %q", got)
	}
	if got := DefaultModelLabel(models, "p/other"); got != "Bot's default (currently p/other)" {
		t.Errorf("label of an unknown model: %q", got)
	}
	if got := DefaultModelLabel(nil, ""); got != "Bot's default" {
		t.Errorf("label without a model: %q", got)
	}
}

// The model goes out on a create only when one is set, and the runs
// are read as the document has them.
func TestScheduleModelAndRuns(t *testing.T) {
	var bodies []map[string]any
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/bots/{bot}/schedules", func(w http.ResponseWriter, r *http.Request) {
		var b map[string]any
		_ = json.NewDecoder(r.Body).Decode(&b)
		bodies = append(bodies, b)
		w.WriteHeader(201)
		io.WriteString(w, `{"id":"s1","bot":"b1","model":"p/kimi"}`)
	})
	mux.HandleFunc("GET /api/bots/{bot}/schedules/{id}/runs", func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"runs":[
		 {"at":"2026-12-19T05:30:02Z","finished":"2026-12-19T05:32:07Z","status":"ok","model":"p/kimi","chat":"c1"},
		 {"at":"2026-12-18T05:30:02Z","status":"failed","error":"gone","chat_deleted":true}],"max":50}`)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	c := New(srv.URL, "t")
	s, err := c.CreateSchedule("b1", NewSchedule{Prompt: "x", Rule: Rule{Kind: "daily", Time: "07:30"}, Model: "p/kimi"})
	if err != nil || s.Model != "p/kimi" || bodies[0]["model"] != "p/kimi" {
		t.Fatalf("create: %+v %v %v", s, err, bodies)
	}
	if _, err := c.CreateSchedule("b1", NewSchedule{Prompt: "x", Rule: Rule{Kind: "daily", Time: "07:30"}}); err != nil {
		t.Fatal(err)
	}
	if _, has := bodies[1]["model"]; has {
		t.Errorf("a schedule on the default sent a model: %v", bodies[1])
	}
	runs, err := c.ScheduleRuns("b1", "s1")
	if err != nil || len(runs) != 2 || runs[0].Took() != "2m5s" || runs[0].Model != "p/kimi" || runs[1].Took() != "" || !runs[1].ChatDeleted || runs[1].Chat != "" {
		t.Fatalf("runs: %+v %v", runs, err)
	}
}
