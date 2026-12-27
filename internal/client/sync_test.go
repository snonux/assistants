package client

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSyncAndTimeline(t *testing.T) {
	id := strings.Repeat("a", 64)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/sync", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"role":"coordinator","conflicts":[{"id":"%s","key":"memory/a"}]}`, id)
	})
	mux.HandleFunc("GET /api/timeline", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("chat") != "one" {
			t.Error("missing filter")
		}
		fmt.Fprint(w, `{"events":[{"recorded_at":"2026-01-01T10:00:00Z","kind":"turn_end","duration_us":2500}]}`)
	})
	mux.HandleFunc("GET /api/sync/"+id, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"local_text":"a","remote_text":"b","proposal":"draft"}`)
	})
	mux.HandleFunc("POST /api/sync/"+id, func(w http.ResponseWriter, r *http.Request) {
		var choice map[string]string
		if json.NewDecoder(r.Body).Decode(&choice) != nil || choice["choose"] != "edit" || choice["text"] != "approved" {
			t.Error("wrong choice")
		}
		fmt.Fprint(w, `{"ok":true}`)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	c := New(srv.URL, "test")
	st, err := c.SyncStatus()
	if err != nil || !strings.Contains(st.String(), id) {
		t.Fatal(st, err)
	}
	timeline, err := c.Timeline("one")
	if err != nil || !strings.Contains(timeline.String(), "2.5ms") {
		t.Fatal(timeline, err)
	}
	v, err := c.Review(id)
	if err != nil || v.Local != "a" || v.Remote != "b" || v.Proposal != "draft" {
		t.Fatal(v, err)
	}
	if err = c.Resolve(id, "edit", "approved"); err != nil {
		t.Fatal(err)
	}
}

func TestVersionsString(t *testing.T) {
	for _, tc := range []struct {
		name string
		v    Versions
		want string
	}{
		{
			name: "full state",
			v:    Versions{Key: "state/schedules", Choices: []string{"local", "remote"}},
			want: "state/schedules\nCheck this record on both servers before choosing which copy to keep.\n" +
				"\nChoices: local, remote\n",
		},
		{
			name: "manual reconciliation",
			v:    Versions{Key: "memory/a", Local: "notes", Proposal: "draft", Choices: []string{}},
			want: "memory/a\nThis object requires manual reconciliation\n",
		},
		{
			name: "editable prose",
			v: Versions{
				Key: "memory/a", Local: "first", Remote: "second",
				Proposal: "first\nsecond", Choices: []string{"local", "remote", "edit"},
			},
			want: "memory/a\n\nLocal\nfirst\n\nPeer\nsecond\n" +
				"\nDraft for review\nfirst\nsecond\n\nChoices: local, remote, edit\n",
		},
		{
			name: "prose without edit",
			v:    Versions{Key: "memory/a", Remote: "notes", Proposal: "draft", Choices: []string{"remote"}},
			want: "memory/a\n\nLocal\n\n\nPeer\nnotes\n\nChoices: remote\n",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.v.String(); got != tc.want {
				t.Fatalf("Versions.String() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestConflictWarningOncePerCommand(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Assistants-Sync-Notice") != "1" {
			t.Error("missing opt-in")
		}
		w.Header().Set("X-Assistants-Sync-Conflicts", "3")
		fmt.Fprint(w, "{}")
	}))
	defer server.Close()
	c := New(server.URL, "test")
	warned := 0
	c.OnConflict = func(n int) { warned += n }
	for range 2 {
		if _, err := c.Info(); err != nil {
			t.Fatal(err)
		}
	}
	if warned != 3 {
		t.Fatal(warned)
	}
}
