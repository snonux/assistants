package client

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestTaskThinkingWords(t *testing.T) {
	for typed, want := range map[string]string{"": "", " default ": "", "Bot": "", "none": "", "off": "off", " High ": "high"} {
		if got := TaskThinking(typed); got != want {
			t.Errorf("TaskThinking(%q) = %q, want %q", typed, got, want)
		}
	}
	if got := DefaultThinkingLabel("high"); got != "Bot's default (currently high)" {
		t.Errorf("label: %q", got)
	}
	if got := DefaultThinkingLabel("off"); got != "Bot's default (currently Off (fastest))" {
		t.Errorf("label of off: %q", got)
	}
	if got := DefaultThinkingLabel(""); got != "Bot's default" {
		t.Errorf("label without a level: %q", got)
	}
}

// Thinking goes out on a create only when one is set, including "off".
func TestScheduleThinkingOnCreate(t *testing.T) {
	var bodies []map[string]any
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/bots/{bot}/schedules", func(w http.ResponseWriter, r *http.Request) {
		var b map[string]any
		_ = json.NewDecoder(r.Body).Decode(&b)
		bodies = append(bodies, b)
		w.WriteHeader(201)
		io.WriteString(w, `{"id":"s1","bot":"b1","thinking":"off"}`)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	c := New(srv.URL, "t")
	s, err := c.CreateSchedule("b1", NewSchedule{Prompt: "x", Rule: Rule{Kind: "daily", Time: "07:30"}, Thinking: "off"})
	if err != nil || s.Thinking != "off" || bodies[0]["thinking"] != "off" {
		t.Fatalf("create: %+v %v %v", s, err, bodies)
	}
	if _, err := c.CreateSchedule("b1", NewSchedule{Prompt: "x", Rule: Rule{Kind: "daily", Time: "07:30"}}); err != nil {
		t.Fatal(err)
	}
	if _, has := bodies[1]["thinking"]; has {
		t.Errorf("a schedule on the default sent a thinking level: %v", bodies[1])
	}
}
