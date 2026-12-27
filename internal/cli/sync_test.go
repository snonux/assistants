package cli

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func syncEndpoint(t *testing.T, handler http.HandlerFunc) func() string {
	t.Helper()
	var mu sync.Mutex
	var calls []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		calls = append(calls, r.Method+" "+r.RequestURI)
		mu.Unlock()
		handler(w, r)
	}))
	t.Cleanup(srv.Close)
	t.Setenv("ASSISTANTS_PASSWORD", "pw")
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("ASSISTANTS_URL", srv.URL)
	return func() string {
		mu.Lock()
		defer mu.Unlock()
		return strings.Join(calls, ",")
	}
}

func TestSyncCommand(t *testing.T) {
	id := strings.Repeat("a", 64)
	for _, tc := range []struct{ command, calls, output string }{
		{"sync", "GET /api/sync", "Sent 4"},
		{"sync status", "GET /api/sync", "Sent 4"},
		{"sync now", "POST /api/sync,GET /api/sync", "Sent 4"},
		{"sync review " + id, "GET /api/sync/" + id, "proposed edit"},
		{"timeline", "GET /api/timeline?chat=", "bot.created"},
		{"timeline chat-1", "GET /api/timeline?chat=chat-1", "bot.created"},
	} {
		t.Run(tc.command, func(t *testing.T) {
			calls := syncEndpoint(t, func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/sync":
					fmt.Fprint(w, `{"role":"coordinator","sent":4}`)
				case "/api/sync/" + id:
					fmt.Fprint(w, `{"key":"memory/a","choices":["edit"],"proposal":"proposed edit"}`)
				case "/api/timeline":
					fmt.Fprint(w, `{"events":[{"kind":"bot.created"}]}`)
				}
			})
			out, stderr, code := cli(t, "", strings.Fields(tc.command)...)
			if code != 0 || !strings.Contains(out, tc.output) || calls() != tc.calls {
				t.Fatalf("exit %d, out %q, err %q, calls %s, want %s", code, out, stderr, calls(), tc.calls)
			}
		})
	}
}

func TestSyncResolve(t *testing.T) {
	id := strings.Repeat("a", 64)
	for _, choice := range []string{"local", "remote", "edit"} {
		t.Run(choice, func(t *testing.T) {
			input := strings.Repeat("x", (256<<10)-1) + "\n"
			want := ""
			if choice == "edit" {
				want = input
			}
			calls := syncEndpoint(t, func(w http.ResponseWriter, r *http.Request) {
				var body struct{ Choose, Text string }
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Error(err)
				}
				if body.Choose != choice || body.Text != want {
					t.Errorf("choice %q with %d bytes", body.Choose, len(body.Text))
				}
			})
			out, stderr, code := cli(t, input, "sync", "resolve", id, choice)
			if code != 0 || out != "" || calls() != "POST /api/sync/"+id {
				t.Fatalf("exit %d, out %q, err %q, calls %s", code, out, stderr, calls())
			}
		})
	}
}

func TestSyncRefusals(t *testing.T) {
	id := strings.Repeat("a", 64)
	syncEndpoint(t, func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected request %s %s", r.Method, r.URL)
	})
	for _, tc := range []struct{ command, input, message string }{
		{"sync resolve " + id + " edit", strings.Repeat("x", (256<<10)+1), "256 KiB"},
		{"sync resolve " + id + " both", "", "choose local, remote or edit"},
		{"sync now extra", "", "assistants sync"},
		{"timeline a b", "", "assistants timeline"},
	} {
		out, stderr, code := cli(t, tc.input, strings.Fields(tc.command)...)
		if code != exitUsage || out != "" || !strings.Contains(stderr, tc.message) {
			t.Errorf("%s: exit %d, out %q, err %q", tc.command, code, out, stderr)
		}
	}
}

func TestSyncNowFailure(t *testing.T) {
	calls := syncEndpoint(t, func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"error":"peer unavailable"}`, http.StatusServiceUnavailable)
	})
	out, stderr, code := cli(t, "", "sync", "now")
	if code == 0 || out != "" || !strings.Contains(stderr, "peer unavailable") || calls() != "POST /api/sync" {
		t.Fatalf("exit %d, out %q, err %q, calls %s", code, out, stderr, calls())
	}
}

func TestSyncReviewChoices(t *testing.T) {
	t.Setenv("ASSISTANTS_PASSWORD", "pw")
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	for _, tc := range []struct{ key, choices, want string }{
		{"state/schedules", `,"choices":["local","remote"]`, "Choices: local, remote"},
		{"memory/a", `,"choices":["remote"]`, "Choices: remote"},
		{"memory/a", `,"choices":[]`, "manual reconciliation"},
		{"state/vault", "", "Choices: local, remote"},
		{"upload/a/b", "", "manual reconciliation"},
		{"memory/a", "", "Choices: local, remote, edit"},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprintf(w, `{"key":%q,"local":{"hash":"a"},"remote":{"hash":"b"}%s}`, tc.key, tc.choices)
		}))
		t.Setenv("ASSISTANTS_URL", srv.URL)
		var out strings.Builder
		err := syncCommand("sync", []string{"review", strings.Repeat("a", 64)}, nil, &out)
		srv.Close()
		if err != nil || !strings.Contains(out.String(), tc.want+"\n") ||
			strings.Contains(out.String(), "Draft for review") != strings.Contains(tc.want, "edit") {
			t.Errorf("%s%s: %q, %v", tc.key, tc.choices, out.String(), err)
		}
	}
}
