package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"syscall"
	"testing"
	"time"

	"git.buetow.org/assistants/internal/bots"
	"git.buetow.org/assistants/internal/client"
)

// syncServer answers imports by the rules of docs/API.md: a chat that
// moved on wants a resolution, a deleted one is a 404.
type syncServer struct {
	head, gone string
	imports    []client.Exchange
}

func (f *syncServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	refuse := func(status int, code string) {
		w.WriteHeader(status)
		fmt.Fprintf(w, `{"error":"refused","code":%q}`, code)
	}
	switch r.URL.Path {
	case "/api/bots":
		fmt.Fprint(w, `{"bots":[{"id":"a","name":"Ada","persona":"other"},{"id":"g","name":"Dr. Greger"}]}`)
	case "/api/bots/g/chats/one/messages":
		fmt.Fprintf(w, `{"id":"one","entries":[{"id":"old","type":"message","message":{"role":"user","content":"before"}},{"id":"t1","type":"message","message":{"role":"assistant","content":"common"}},{"id":%q,"type":"message","message":{"role":"user","content":"from the web"}}]}`, f.head)
	case "/api/bots/g/chats/import":
		var x client.Exchange
		_ = json.NewDecoder(r.Body).Decode(&x)
		f.imports = append(f.imports, x)
		switch {
		case x.Chat != "" && x.Chat == f.gone:
			refuse(404, "not_found")
		case x.Chat == "one" && x.Base != f.head && (x.Resolution == "" || x.Expected != f.head):
			refuse(409, "conflict")
		case x.Chat == "" || x.Resolution == "branch":
			fmt.Fprintf(w, `{"chat":"two","revision":%q}`, x.ID)
		default:
			f.head = x.ID
			fmt.Fprintf(w, `{"chat":%q,"revision":%q}`, x.Chat, x.ID)
		}
	default:
		refuse(404, "not_found")
	}
}

func syncFixture(t *testing.T) (*syncServer, *directSession) {
	t.Helper()
	directEnv(t)
	f := &syncServer{head: "t1"}
	server := httptest.NewServer(f)
	t.Cleanup(server.Close)
	t.Setenv("ASSISTANTS_URL", server.URL)
	t.Setenv("ASSISTANTS_PASSWORD", "example")
	s := &directSession{server: server.URL}
	s.bot.ID, s.bot.Name = "g", "Dr. Greger"
	s.turns = []client.Exchange{{ID: "t1", Prompt: "p1"}, {ID: "t2", Prompt: "p2"}, {ID: "t3", Prompt: "p3"}}
	s.synced, s.chat, s.base = 1, "one", "t1"
	return f, s
}

func wantSync(t *testing.T, s *directSession, arg, refusal string) string {
	t.Helper()
	var out strings.Builder
	err := s.interruptibleSync(arg, &out)
	if refusal == "" && err != nil || refusal != "" && (err == nil || !strings.Contains(err.Error(), refusal)) {
		t.Fatalf("/sync %s: %v, want %q", arg, err, refusal)
	}
	return out.String()
}

func TestDirectSyncConflict(t *testing.T) {
	for _, choice := range []string{"merge", "branch"} {
		t.Run(choice, func(t *testing.T) {
			f, s := syncFixture(t)
			f.head = "web1"
			wantSync(t, s, choice, "nothing to resolve") // not asked yet
			shown := wantSync(t, s, "", "/sync merge")
			if !strings.Contains(shown, "from the web") || !strings.Contains(shown, "p2") || strings.Contains(shown, "common") || strings.Contains(shown, "p1") {
				t.Fatalf("continuations: %s", shown)
			}
			// It moved on again: the user has not seen that yet.
			f.head = "web2"
			wantSync(t, s, choice, "/sync merge")
			wantSync(t, s, choice, "")
			first, rest := f.imports[len(f.imports)-2], f.imports[len(f.imports)-1]
			if first.ID != "t2" || first.Resolution != choice || first.Expected != "web2" {
				t.Fatalf("first: %+v", first)
			}
			want := map[string]string{"merge": "one", "branch": "two"}[choice]
			if rest.ID != "t3" || rest.Resolution != "" || rest.Expected != "" || rest.Base != "t2" || rest.Chat != want || s.chat != want {
				t.Fatalf("rest: %+v", rest)
			}
			wantSync(t, s, choice, "nothing to resolve")
		})
	}
}

func TestDirectSyncDeletedChat(t *testing.T) {
	f, s := syncFixture(t)
	wantSync(t, s, "new", "nothing to resolve")
	f.gone = "one"
	wantSync(t, s, "", "/sync new")
	f.imports = nil
	wantSync(t, s, "new", "")
	// All turns go again, under IDs the server has no receipt for.
	if len(f.imports) != 3 || f.imports[0].Prompt != "p1" || f.imports[0].Chat != "" || f.imports[0].ID == "t1" || f.imports[2].Chat != "two" {
		t.Fatalf("imports: %+v", f.imports)
	}
}

func TestDirectSyncChoosesBot(t *testing.T) {
	f, s := syncFixture(t)
	s.bot.ID, s.bot.Name, s.bot.Persona = "", "Assistant", ""
	s.synced, s.chat, s.base = 0, "", ""
	wantSync(t, s, "", "Ada, Dr. Greger")
	wantSync(t, s, "nobody", "no bot named")
	wantSync(t, s, "dr. greger", "")
	if len(f.imports) != 3 || s.bot.ID != "g" || s.bot.Persona != "" {
		t.Fatalf("imports %+v, bot %+v", f.imports, s.bot)
	}
	wantSync(t, s, "Ada", "already belongs to Dr. Greger")

	// A deleted bot is let go of, so that another can be named.
	_, s = syncFixture(t)
	s.bot.ID, s.synced, s.chat, s.base = "deleted", 0, "", ""
	wantSync(t, s, "", "choose another bot")
	wantSync(t, s, "Dr. Greger", "")
}

// The other requests of a sync can hang as well.
func TestDirectSyncInterruptedElsewhere(t *testing.T) {
	for _, stuck := range []string{"/api/bots", "/messages"} {
		f, s := syncFixture(t)
		f.head = "web1" // a conflict, which reads the messages
		target, _ := url.Parse(s.server)
		proxy := httputil.NewSingleHostReverseProxy(target)
		reached := make(chan struct{})
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !strings.HasSuffix(r.URL.Path, stuck) {
				proxy.ServeHTTP(w, r)
				return
			}
			close(reached)
			select {
			case <-r.Context().Done():
			case <-time.After(5 * time.Second): // or the red run hangs
			}
		}))
		t.Cleanup(srv.Close)
		t.Setenv("ASSISTANTS_URL", srv.URL)
		s.server = srv.URL
		arg := ""
		if stuck == "/api/bots" {
			s.bot, arg = bots.Bot{}, "ada"
		}
		go func() {
			<-reached
			_ = syscall.Kill(syscall.Getpid(), syscall.SIGINT)
		}()
		start := time.Now()
		wantSync(t, s, arg, "interrupted")
		if time.Since(start) > 4*time.Second {
			t.Errorf("%s: Ctrl-C did nothing", stuck)
		}
	}
}

// Ctrl-C while the server does not answer ends the sync, not the process
// with its turns. The next /sync sends the same exchange again.
func TestDirectSyncInterrupted(t *testing.T) {
	f, s := syncFixture(t)
	reached := make(chan struct{})
	slow := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		close(reached)
		<-r.Context().Done()
	}))
	defer slow.Close()
	good := s.server
	t.Setenv("ASSISTANTS_URL", slow.URL)
	s.server = slow.URL
	go func() {
		<-reached
		_ = syscall.Kill(syscall.Getpid(), syscall.SIGINT)
	}()
	wantSync(t, s, "", "interrupted")
	if s.synced != 1 || len(s.turns) != 3 {
		t.Fatalf("synced %d of %d", s.synced, len(s.turns))
	}
	t.Setenv("ASSISTANTS_URL", good)
	s.server = good
	wantSync(t, s, "", "")
	if len(f.imports) != 2 || f.imports[0].ID != "t2" {
		t.Fatalf("imports: %+v", f.imports)
	}
}
