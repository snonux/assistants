package cli

import (
	"bytes"
	"encoding/json"
	"git.buetow.org/assistants/internal/bots"
	"git.buetow.org/assistants/internal/client"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// Tests of API level 6 on the command line: the saved logins, the
// browser flags of `bots edit`, `assistants confirm`, and what `ask`
// does with a question of the bot's browser.

// browseServer is the server's side of it.
type browseServer struct {
	mu      sync.Mutex
	calls   []string // "METHOD path body"
	api     int
	browser bool
	vault   bool
	waiting string // the JSON list of GET …/confirmations
}

func newBrowseServer(t *testing.T) *browseServer {
	b := &browseServer{api: 6, browser: true, vault: true, waiting: "[]"}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		b.mu.Lock()
		defer b.mu.Unlock()
		b.calls = append(b.calls, r.Method+" "+r.URL.Path+" "+string(body))
		b.serve(w, r, string(body))
	}))
	t.Cleanup(srv.Close)
	t.Setenv("ASSISTANTS_URL", srv.URL)
	t.Setenv("ASSISTANTS_PASSWORD", "pw")
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	return b
}

func (b *browseServer) serve(w http.ResponseWriter, r *http.Request, body string) {
	switch {
	case r.URL.Path == "/api/info":
		json.NewEncoder(w).Encode(map[string]any{"api": b.api, "browser": b.browser, "vault": b.vault, "browser_reason": "No browser pod is configured."})
	case r.URL.Path == "/api/bots" && r.Method == "GET":
		io.WriteString(w, `{"bots":[{"id":"b1","name":"Ada","vault":["v1"],"last_chat":"c1"},{"id":"b2","name":"Lin"}]}`)
	case r.URL.Path == "/api/vault" && r.Method == "GET":
		io.WriteString(w, `{"entries":[{"id":"v1","label":"Gazette","origins":["https://gazette.example"],"username":"ada","updated":"2026-12-19T10:00:00Z"},
			{"id":"v2","label":"Bank","origins":["https://bank.example"],"username":"","updated":"2026-12-18T10:00:00Z"}]}`)
	case r.URL.Path == "/api/vault" && strings.Contains(body, "ftp://"):
		w.WriteHeader(400)
		io.WriteString(w, `{"error":"A site is an address like https://example.org.","code":"bad_request"}`)
	case strings.HasSuffix(r.URL.Path, "/confirmations"):
		io.WriteString(w, `{"confirmations":`+b.waiting+`}`)
	case strings.HasSuffix(r.URL.Path, "/confirmations/gone"):
		w.WriteHeader(404)
		io.WriteString(w, `{"error":"This question is not waiting any more.","code":"confirmation_gone"}`)
	default:
		io.WriteString(w, `{"id":"v9","label":"Shop","origins":["https://shop.example"],"name":"Ada","ok":true}`)
	}
}

func (b *browseServer) called(prefix string) string {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, c := range b.calls {
		if strings.HasPrefix(c, prefix) {
			return c
		}
	}
	return ""
}

func TestVaultRefusesAPasswordOnTheCommandLine(t *testing.T) {
	b := newBrowseServer(t)
	for _, args := range [][]string{
		{"vault", "add", "Shop", "--site", "https://shop.example", "--password", "hunter2"},
		{"vault", "add", "Shop", "--site", "https://shop.example", "--password=hunter2"},
		{"vault", "edit", "Gazette", "-password", "hunter2"},
		{"vault", "add", "Shop", "-p", "hunter2"},
	} {
		out, errOut, code := cli(t, "", args...)
		if code != exitUsage || !strings.Contains(errOut, "shell's history") || !strings.Contains(errOut, "--password is not taken") {
			t.Errorf("%v: exit %d, %q", args, code, errOut)
		}
		if strings.Contains(out+errOut, "hunter2") {
			t.Errorf("%v: the password is echoed back: %q", args, errOut)
		}
	}
	if len(b.calls) != 0 {
		t.Errorf("the server was asked: %v", b.calls)
	}
}

func TestVaultListAddEditRm(t *testing.T) {
	b := newBrowseServer(t)
	out, _, code := cli(t, "", "vault")
	if code != exitOK || !strings.Contains(out, "v1  Gazette  https://gazette.example  ada  changed 2026-12-19") || !strings.Contains(out, "Bank  https://bank.example  -") {
		t.Fatalf("list: %d %q", code, out)
	}
	// The password comes from the pipe, exactly as it is, and is not printed.
	out, errOut, code := cli(t, " s3cret pw \n", "vault", "add", "Shop", "--site", "https://shop.example", "--user", "ada")
	if code != exitOK || !strings.Contains(out, "Saved the login Shop") || strings.Contains(out+errOut, "s3cret") {
		t.Fatalf("add: %d %q %q", code, out, errOut)
	}
	if got := b.called("POST /api/vault "); !strings.Contains(got, `"password":" s3cret pw "`) || !strings.Contains(got, `"origins":["https://shop.example"]`) || !strings.Contains(got, `"username":"ada"`) {
		t.Errorf("created with %q", got)
	}
	if _, errOut, code := cli(t, "", "vault", "add", "Shop", "--site", "https://shop.example"); code == exitOK || !strings.Contains(errOut, "no password") {
		t.Errorf("no password: %d %q", code, errOut)
	}
	_, errOut, code = cli(t, "pw\n", "vault", "add", "Old", "--site", "ftp://old.example")
	if code == exitOK || !strings.Contains(errOut, "A site is an address like https://example.org.") {
		t.Errorf("the server's sentence: %d %q", code, errOut)
	}
	if _, errOut, _ := cli(t, "pw\n", "vault", "add", "Plain", "--site", "http://plain.example"); !strings.Contains(errOut, "is not https") {
		t.Errorf("http is warned about: %q", errOut)
	}
	// Edit: only what was named is sent; the password only with --new-password.
	if _, _, code := cli(t, "", "vault", "edit", "gazette", "--user", "ada2"); code != exitOK {
		t.Fatal("edit failed")
	}
	if got := b.called("PUT /api/vault/v1 "); got != `PUT /api/vault/v1 {"username":"ada2"}` {
		t.Errorf("edit sent %q", got)
	}
	if _, _, code := cli(t, "new-pw\n", "vault", "edit", "v2", "--new-password"); code != exitOK || b.called("PUT /api/vault/v2 ") != `PUT /api/vault/v2 {"password":"new-pw"}` {
		t.Errorf("new password: %d %q", code, b.called("PUT /api/vault/v2 "))
	}
	if _, _, code := cli(t, "", "vault", "edit", "Gazette"); code != exitUsage {
		t.Errorf("an edit without a field: exit %d", code)
	}
	// rm says which bots lose it, and asks.
	out, _, _ = cli(t, "\n", "vault", "rm", "Gazette")
	if !strings.Contains(out, "These bots lose it: Ada.") || !strings.Contains(out, "not deleted") || b.called("DELETE") != "" {
		t.Errorf("rm without a yes: %q", out)
	}
	out, _, _ = cli(t, "", "vault", "rm", "Bank", "--yes")
	if !strings.Contains(out, "Deleted the saved login Bank. No bot uses it.") || b.called("DELETE /api/vault/v2") == "" {
		t.Errorf("rm: %q", out)
	}
}

func TestVaultAndBrowserFlagsOnAServerWithout(t *testing.T) {
	b := newBrowseServer(t)
	b.api = 5
	for _, args := range [][]string{{"vault"}, {"confirm", "Ada", "last"}, {"bots", "edit", "Ada", "--browser", "on"}, {"bots", "edit", "Ada", "--vault-entries", "Gazette"}, {"bots", "create", "New", "--browser-submit", "ask"}} {
		if _, errOut, code := cli(t, "", args...); code == exitOK || !strings.Contains(errOut, "needs assistants 0.5.0") {
			t.Errorf("%v on an old server: %d %q", args, code, errOut)
		}
	}
	if b.called("PATCH") != "" || b.called("POST /api/bots") != "" {
		t.Errorf("an old server was sent the fields: %v", b.calls)
	}
	b.api, b.browser, b.vault = 6, false, false
	if _, errOut, code := cli(t, "", "vault"); code == exitOK || !strings.Contains(errOut, "This server keeps no saved logins.") {
		t.Errorf("no vault: %d %q", code, errOut)
	}
	if _, errOut, code := cli(t, "", "bots", "edit", "Ada", "--browser", "on"); code == exitOK || !strings.Contains(errOut, "--browser on: No browser pod is configured.") {
		t.Errorf("no browser: %d %q", code, errOut)
	}
	if _, _, code := cli(t, "", "bots", "edit", "Ada", "--browser", "off"); code != exitOK {
		t.Error("switching it off must work anywhere")
	}
}

func TestBotsEditBrowserFlags(t *testing.T) {
	b := newBrowseServer(t)
	_, errOut, code := cli(t, "", "bots", "edit", "Ada", "--browser", "on", "--browser-submit", "allow-all", "--browser-domains", "example.org, shop.example", "--vault-entries", "bank,v1")
	if code != exitOK {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	var sent map[string]any
	if err := json.Unmarshal([]byte(strings.TrimPrefix(b.called("PATCH /api/bots/b1 "), "PATCH /api/bots/b1 ")), &sent); err != nil {
		t.Fatal(err, b.calls)
	}
	if sent["browser"] != true || sent["browser_submit"] != "allow-all" || len(sent["browser_domains"].([]any)) != 2 || sent["vault"].([]any)[0] != "v2" || sent["vault"].([]any)[1] != "v1" {
		t.Errorf("sent %v", sent)
	}
	if !strings.Contains(errOut, "The bot may send anything it typed to any site without asking.") {
		t.Errorf("allow-all is warned about: %q", errOut)
	}
	for _, bad := range [][]string{{"--browser", "yes"}, {"--browser-submit", "always"}, {"--vault-entries", "Nope"}} {
		if _, _, code := cli(t, "", append([]string{"bots", "edit", "Ada"}, bad...)...); code == exitOK {
			t.Errorf("%v was taken", bad)
		}
	}
}

const waitingJSON = `[{"id":"q1","kind":"submit","text":"t","requests":[{"origin":"https://example.org","path":"/form","method":"POST",
	"fields":[{"label":"Name","value":"Ada"},{"label":"Password","value":"••••••","masked":true}]}],"expires_at":"2099-01-01T00:00:00Z"}]`

func TestConfirmShowsAndAnswers(t *testing.T) {
	b := newBrowseServer(t)
	out, _, code := cli(t, "", "confirm", "Ada", "last")
	if code != exitOK || !strings.Contains(out, "Nothing is waiting") {
		t.Fatalf("nothing waiting: %d %q", code, out)
	}
	b.waiting = waitingJSON
	out, _, _ = cli(t, "", "confirm", "Ada", "c1")
	for _, want := range []string{"Send this form?", "To: https://example.org", "POST /form", "Name: Ada", "Password: ••••••"} {
		if !strings.Contains(out, want) {
			t.Errorf("the question lacks %q: %q", want, out)
		}
	}
	if b.called("POST") != "" {
		t.Fatal("looking answered")
	}
	out, _, code = cli(t, "", "confirm", "Ada", "last", "yes")
	if code != exitOK || !strings.Contains(out, "You allowed sending to https://example.org.") || b.called("POST /api/bots/b1/chats/c1/confirmations/q1 ") != `POST /api/bots/b1/chats/c1/confirmations/q1 {"answer":"yes"}` {
		t.Errorf("yes: %d %q %v", code, out, b.calls)
	}
	if _, _, code := cli(t, "", "confirm", "Ada", "last", "maybe"); code != exitUsage {
		t.Errorf("maybe: exit %d", code)
	}
	b.waiting = strings.Replace(waitingJSON, `"q1"`, `"gone"`, 1)
	if _, errOut, code := cli(t, "", "confirm", "Ada", "last", "no"); code == exitOK || !strings.Contains(errOut, "already answered or has expired") {
		t.Errorf("gone: %d %q", code, errOut)
	}
}

// confirmScenario asks once and settles when the question closed.
func confirmScenario(f *fakeServer, closeWith string) func(*fakeConn, map[string]any) {
	return func(c *fakeConn, p map[string]any) {
		c.ack(p, "started")
		c.event(map[string]any{"type": "agent_start"})
		var q map[string]any
		_ = json.Unmarshal([]byte(waitingJSON[1:len(waitingJSON)-1]), &q)
		q["type"] = "browser_confirm"
		c.event(q)
		answer := closeWith
		if answer == "" {
			answer = strings.TrimPrefix(<-f.confirmAnswers, "q1=")
		}
		c.event(map[string]any{"type": "browser_confirm_closed", "id": "q1", "answer": answer})
		c.assistantStart()
		c.delta("Done.")
		c.event(map[string]any{"type": "message_end", "message": map[string]any{"role": "assistant", "stopReason": "stop"}})
		c.event(map[string]any{"type": "agent_settled"})
	}
}

func TestAskWithoutATerminalSaysHowToAnswerAndEndsNotConfirmed(t *testing.T) {
	f := newFakeServer(t)
	f.onPrompt = confirmScenario(f, "expired")
	code, out, errOut := runAskArgs(t, "", "--json", "send the form")
	// Nobody answered: the run did not do what was asked, and a script
	// has to see that in the exit code, not only on stderr.
	if code != exitUnconfirmed {
		t.Fatalf("exit %d, want %d: %s", code, exitUnconfirmed, errOut)
	}
	for _, want := range []string{"Send this form?", "To: https://example.org", "A confirmation is waiting", "assistants confirm bot-1 chat-1 yes", "not confirmed: Not sent: nobody answered in time."} {
		if !strings.Contains(errOut, want) {
			t.Errorf("stderr lacks %q:\n%s", want, errOut)
		}
	}
	var res askResult
	if err := json.Unmarshal([]byte(out), &res); err != nil || len(res.Confirmations) != 1 || res.Confirmations[0].Answer != "expired" || res.Confirmations[0].Origin != "https://example.org" {
		t.Errorf("result: %+v %v", res, err)
	}
	if len(f.confirmAnswers) != 0 {
		t.Error("a run without a terminal answered the question")
	}
}

// askOnTerminal runs ask with typed as what the person types when asked.
func askOnTerminal(t *testing.T, typed string, args ...string) (stderr string, err error) {
	t.Helper()
	var out, errb bytes.Buffer
	o, err := parseAsk(args, strings.NewReader(""), &errb)
	if err != nil {
		t.Fatal(err)
	}
	c, err := connect()
	if err != nil {
		t.Fatal(err)
	}
	r := newAskRun(o, c, &out, &errb)
	pr, pw := io.Pipe()
	r.confirmIn = pr
	go func() {
		for _, line := range strings.SplitAfter(typed, "\n") {
			time.Sleep(30 * time.Millisecond) // a person: after the question is on screen
			_, _ = io.WriteString(pw, line)
		}
	}()
	err = r.run()
	return errb.String(), err
}

func TestAskOnATerminalAsksAndEnterAloneIsNoAnswer(t *testing.T) {
	f := newFakeServer(t)
	f.onPrompt = confirmScenario(f, "")
	errOut, err := askOnTerminal(t, "\nsure\ny\n", "send the form")
	if err != nil {
		t.Fatal(err, errOut)
	}
	if n := strings.Count(errOut, "Enter alone is no answer"); n != 3 {
		t.Errorf("asked %d times, want 3 (the question, after Enter, after a word):\n%s", n, errOut)
	}
	if !strings.Contains(errOut, "Send: type y") || strings.Contains(errOut, "not confirmed") {
		t.Errorf("stderr:\n%s", errOut)
	}

	f.onPrompt = confirmScenario(f, "")
	errOut, err = askOnTerminal(t, "n\n", "send the form")
	if err != nil || !strings.Contains(errOut, "not confirmed: Not sent: you declined.") {
		t.Errorf("declined: %v\n%s", err, errOut)
	}
}

// What `bots edit --browser …` and `--vault-entries …` set, `bots list`
// says at the end of a bot's line: the switches are not write-only.
func TestBotsListShowsBrowserAndVault(t *testing.T) {
	list := []bots.Bot{
		{ID: "b1", Name: "Ada", Model: "p/m", Browser: true, Vault: []string{"v1", "v2"}},
		{ID: "b2", Name: "Lin", Model: "p/m", Vault: []string{"v1"}},
		{ID: "b3", Name: "No", Model: "p/m"},
	}
	var out bytes.Buffer
	if err := botsCommand(fakeSource{}, list, []string{"list"}, &out); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 3 {
		t.Fatalf("one line per bot: %q", out.String())
	}
	for n, want := range []string{"p/m  browser  vault:2", "p/m  vault:1", "p/m"} {
		if !strings.HasSuffix(lines[n], want) {
			t.Errorf("bot %d: %q, want it to end with %q", n+1, lines[n], want)
		}
	}
}

func TestMailApprovalNeedsSpecificID(t *testing.T) {
	list := []client.Confirmation{{ID: "first", Kind: "mail"}}
	var out bytes.Buffer
	if err := printConfirmations(list, &out); err != nil || !strings.Contains(out.String(), "--id ID") {
		t.Fatalf("missing approval instructions: %q, %v", out.String(), err)
	}
	err := answerConfirmation(nil, "bot", "chat", list, "", true, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "--id") {
		t.Fatal(err)
	}
}
