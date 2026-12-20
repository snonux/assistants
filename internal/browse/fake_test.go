package browse

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"git.buetow.org/assistants/internal/bots"
	"git.buetow.org/assistants/internal/vault"
)

const (
	testToken = "daemon-token-0123456789abcdef0123456789"
	botID     = "11111111-1111-4111-8111-111111111111"
	chatID    = "22222222-2222-4222-8222-222222222222"
	ticket    = "0123456789abcdef0123456789abcdef"
	site      = "https://gazette.test"
	// planted is the password of the tests. It may be seen in exactly
	// one place: the body of a fill_secret request to the daemon.
	planted = "s3cr3t-Lovelace-1815!"
)

// fakeDaemon plays assistants-browserd: it records what it is asked and
// answers from a script, or with a default per verb.
type fakeDaemon struct {
	t  *testing.T
	mu sync.Mutex
	// acts and confirms are the bodies received, in order.
	acts     []map[string]any
	confirms []map[string]string
	closed   []string
	// closedBots are the bots whose browser was stopped; bots are the
	// bot ids of all other calls, one per call.
	closedBots []string
	bots       []string
	shared     map[string][]byte
	// script answers the next calls of a verb ("click", "confirm", …).
	script map[string][]Result
	files  map[string][]byte // downloads by handle
	// echo is added to every result text: a page that prints back what
	// was typed into it.
	echo string
	url  string // the page's address
}

func (d *fakeDaemon) next(verb string, fallback Result) Result {
	d.mu.Lock()
	defer d.mu.Unlock()
	res := fallback
	if q := d.script[verb]; len(q) > 0 {
		res, d.script[verb] = q[0], q[1:]
	}
	if res.URL == "" {
		res.URL = d.url
	}
	res.Text += d.echo
	return res
}

func (d *fakeDaemon) queue(verb string, res ...Result) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.script[verb] = append(d.script[verb], res...)
}

// The daemon's texts as it writes them: what comes from the page inside
// the wrapper, its own sentences outside.
const loginPage = "<untrusted-content source=\"web page\">\nPage: Sign in\nURL: https://gazette.test/login\n\nElements:\n[7] textbox \"User name\" (empty)\n[8] textbox \"Password\" (empty)\n[9] button \"Sign in\"\n</untrusted-content>\n"

func (d *fakeDaemon) act(w http.ResponseWriter, r *http.Request) {
	var args map[string]any
	_ = json.NewDecoder(r.Body).Decode(&args)
	d.mu.Lock()
	d.acts = append(d.acts, args)
	d.mu.Unlock()
	verb, _ := args["action"].(string)
	fallback := Result{State: "ok", Text: "Did " + verb + ".\n"}
	switch verb {
	case "outline":
		fallback.Text = loginPage
	case "fill_secret", "fill":
		fallback.Text = "<untrusted-content source=\"web page\">\nFilled: [8] textbox \"Password\" = (the stored login, hidden).\n\nElements of the form:\n[7] textbox \"User name\" = \"ada\"\n[8] textbox \"Password\" (filled, hidden)\n[9] button \"Sign in\"\n</untrusted-content>\nNext: the form is filled but NOT sent yet. Click its button to send it.\n"
	}
	_ = json.NewEncoder(w).Encode(d.next(verb, fallback))
}

func (d *fakeDaemon) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/bots/{bot}/chats/{chat}/act", d.act)
	mux.HandleFunc("POST /v1/bots/{bot}/chats/{chat}/confirm", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		d.mu.Lock()
		d.confirms = append(d.confirms, body)
		d.mu.Unlock()
		text := notSentLine + "\nElements:\n[9] button \"Send\"\n"
		if body["answer"] == "yes" {
			text = sentLine + "\nPage: Thank you\n"
		}
		_ = json.NewEncoder(w).Encode(d.next("confirm", Result{State: "ok", Text: text}))
	})
	mux.HandleFunc("GET /v1/bots/{bot}/chats/{chat}/downloads/{handle}", func(w http.ResponseWriter, r *http.Request) {
		data, ok := d.files[r.PathValue("handle")]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(data)
	})
	mux.HandleFunc("PUT /v1/bots/{bot}/chats/{chat}/uploads", func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		d.mu.Lock()
		d.shared[r.URL.Query().Get("name")] = data
		d.mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{"handle": "u-1", "name": r.URL.Query().Get("name"), "size": len(data)})
	})
	mux.HandleFunc("DELETE /v1/bots/{bot}/chats/{chat}", func(w http.ResponseWriter, r *http.Request) {
		d.mu.Lock()
		d.closed = append(d.closed, r.PathValue("chat"))
		d.mu.Unlock()
		_, _ = io.WriteString(w, `{"closed":true}`)
	})
	mux.HandleFunc("DELETE /v1/bots/{bot}", func(w http.ResponseWriter, r *http.Request) {
		d.mu.Lock()
		d.closedBots = append(d.closedBots, r.PathValue("bot"))
		d.mu.Unlock()
		_, _ = io.WriteString(w, `{"stopped":true}`)
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+testToken {
			d.t.Errorf("a request to the daemon without its token: %s %s", r.Method, r.URL.Path)
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if bot := r.PathValue("bot"); bot != "" || strings.HasPrefix(r.URL.Path, "/v1/bots/") {
			d.mu.Lock()
			d.bots = append(d.bots, strings.SplitN(strings.TrimPrefix(r.URL.Path, "/v1/bots/"), "/", 2)[0])
			d.mu.Unlock()
		}
		mux.ServeHTTP(w, r)
	})
}

// dirWriter plays the runner: it writes into a directory, 0644 as the
// runner does, and "converts" a PDF by taking the text after its
// header.
type dirWriter struct{ dir string }

func (w dirWriter) Write(path string, data []byte) error {
	full := filepath.Join(w.dir, path)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		return err
	}
	return os.WriteFile(full, data, 0o644)
}

func (w dirWriter) Convert(from, to string) error {
	data, err := os.ReadFile(filepath.Join(w.dir, from))
	if err != nil {
		return err
	}
	text, ok := bytes.CutPrefix(data, []byte("%PDF-1.4\n"))
	if !ok {
		return errors.New("not a document")
	}
	return os.WriteFile(filepath.Join(w.dir, to), text, 0o644)
}

// rig is a Service wired to the fakes, with everything it says and
// writes kept for the checks.
type rig struct {
	t      *testing.T
	s      *Service
	d      *fakeDaemon
	home   string
	bot    *bots.Bot
	vault  *vault.Store
	caller *Caller
	log    *bytes.Buffer

	mu         sync.Mutex
	events     []map[string]any
	unattended bool
	// onConfirm answers a confirmation as soon as it is raised.
	onConfirm func(id string)
}

func (r *rig) note(typ string, fields map[string]any) {
	ev := map[string]any{"type": typ}
	for k, v := range fields {
		ev[k] = v
	}
	r.mu.Lock()
	r.events = append(r.events, ev)
	hook := r.onConfirm
	r.mu.Unlock()
	if typ == "browser_confirm" && hook != nil {
		go hook(fields["id"].(string))
	}
}

func (r *rig) eventTypes() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var types []string
	for _, ev := range r.events {
		t := ev["type"].(string)
		if a, ok := ev["answer"].(string); ok {
			t += ":" + a
		}
		types = append(types, t)
	}
	return strings.Join(types, " ")
}

// answer makes the rig's user say yes or no to every confirmation.
func (r *rig) answer(yes bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.onConfirm = func(id string) {
		if err := r.s.Confirms.Answer(botID, chatID, id, yes); err != nil {
			r.t.Errorf("answering %s: %v", id, err)
		}
	}
}

func newRig(t *testing.T) *rig {
	t.Helper()
	r := &rig{t: t, home: t.TempDir(), log: &bytes.Buffer{}}
	r.d = &fakeDaemon{t: t, script: map[string][]Result{}, files: map[string][]byte{}, shared: map[string][]byte{}, url: site + "/login"}
	srv := httptest.NewServer(r.d.handler())
	t.Cleanup(srv.Close)
	root, err := os.OpenRoot(r.home)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Close() })
	n := 0
	r.vault, err = vault.Open(filepath.Join(t.TempDir(), "vault"), "test-key", "", func() string { n++; return fmt.Sprintf("aaaaaaaa-%04d", n) })
	if err != nil {
		t.Fatal(err)
	}
	r.bot = &bots.Bot{ID: botID, Name: "Test", Browsing: bots.Browsing{Browser: true, BrowserSubmit: bots.SubmitAsk}}
	done := make(chan struct{})
	r.caller = &Caller{BotID: botID, ChatID: chatID, Note: r.note, RunDone: func() <-chan struct{} { return done }, Unattended: func() bool {
		r.mu.Lock()
		defer r.mu.Unlock()
		return r.unattended
	}}
	r.s = &Service{
		Daemon: NewClient(srv.URL, testToken), Confirms: NewConfirms(), Vault: r.vault, HomeRoot: root, AgentHome: "/home/agent",
		Lookup: func(tk string) *Caller {
			if tk == ticket {
				return r.caller
			}
			return nil
		},
		Bot: func(id string) (*bots.Bot, error) { copyOf := *r.bot; return &copyOf, nil },
		Place: func(*Caller) *Place {
			return &Place{Writer: dirWriter{r.home}, Root: root, WriteDir: "bots/" + botID, ReadDir: "bots/" + botID, Listed: true}
		},
		minWait: 50 * time.Millisecond, LoginWait: 300 * time.Millisecond,
	}
	old := log.Writer()
	log.SetOutput(r.log)
	t.Cleanup(func() { log.SetOutput(old) })
	return r
}

func (r *rig) act(args string) Reply {
	r.t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(args), &m); err != nil {
		r.t.Fatal(err)
	}
	return r.s.Act(context.Background(), r.caller, m)
}

// login stores the test login and allows it for the bot.
func (r *rig) login() vault.Info {
	r.t.Helper()
	label, user, pw, origins := "Gazette", "ada", planted, []string{site}
	in, err := r.vault.Create(vault.Change{Label: &label, Username: &user, Password: &pw, Origins: &origins})
	if err != nil {
		r.t.Fatal(err)
	}
	r.bot.Vault = []string{in.ID}
	return in
}

// held is a daemon result that waits for a confirmation.
func held(lead, origin string, masked bool, seconds int) Result {
	reqs, _ := json.Marshal([]map[string]any{{"origin": origin, "path": "/form", "method": "POST",
		"fields": []map[string]any{{"label": "Name", "value": "Ada"}, {"label": "Password", "value": "••••••", "masked": masked}}}})
	return Result{State: "needs_confirmation", Text: lead + "\nThis sends data. Nothing has been sent yet: the user is being asked to confirm.\nThe page wants to send this to " + origin + "/form (POST):\n- Name: Ada\n",
		Confirmation: &Confirmation{Token: "tok-" + lead, ExpiresIn: seconds, Text: "The page wants to send this to " + origin + "/form (POST):\n- Name: Ada\n", Requests: reqs}}
}

func wantIn(t *testing.T, what, got string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(got, want) {
			t.Errorf("%s: want %q in:\n%s", what, want, got)
		}
	}
}
