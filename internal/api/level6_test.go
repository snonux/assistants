package api

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"git.buetow.org/assistants/internal/bots"
	"git.buetow.org/assistants/internal/browse"
	"git.buetow.org/assistants/internal/sessions"
	"git.buetow.org/assistants/internal/vault"
)

// The checks of API level 6: the browser's confirmations and the vault.

// browserEnv is an env with a vault and a forwarder whose daemon holds
// every click for confirmation.
type browserEnv struct {
	*env
	tools *httptest.Server // the loopback tool routes, as the extension calls them

	mu       sync.Mutex
	confirms []string // the answers the daemon heard
	closed   []string // the chat contexts it was told to close
}

func newBrowserEnv(t *testing.T) *browserEnv {
	t.Helper()
	b := &browserEnv{env: newEnv(t)}
	daemon := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b.mu.Lock()
		defer b.mu.Unlock()
		switch {
		case strings.HasSuffix(r.URL.Path, "/act"):
			_, _ = io.WriteString(w, `{"state":"needs_confirmation","text":"Clicked [9] button \"Send\".\nThis sends data. Nothing has been sent yet.\n",
				"confirmation":{"token":"daemon-token-of-the-hold","expires_in_seconds":120,"text":"The page wants to send this to https://example.org/form (POST):\n- Name: Ada\n",
				"requests":[{"origin":"https://example.org","path":"/form","method":"POST","fields":[{"label":"Name","value":"Ada"}]}]}}`)
		case strings.HasSuffix(r.URL.Path, "/confirm"):
			var body struct{ Answer string }
			_ = json.NewDecoder(r.Body).Decode(&body)
			b.confirms = append(b.confirms, body.Answer)
			_, _ = io.WriteString(w, `{"state":"ok","text":"The user confirmed. It was sent.\nPage: Thank you\n"}`)
		case r.Method == http.MethodDelete:
			b.closed = append(b.closed, filepath.Base(r.URL.Path))
			_, _ = io.WriteString(w, `{"closed":true}`)
		}
	}))
	t.Cleanup(daemon.Close)
	var err error
	if b.server.Vault, err = vault.Open(filepath.Join(b.config, "vault"), "test-key", "", bots.NewID); err != nil {
		t.Fatal(err)
	}
	m := b.server.Chats
	svc := &browse.Service{Daemon: browse.NewClient(daemon.URL, "x"), Confirms: browse.NewConfirms(), Vault: b.server.Vault,
		Bot: b.server.Bots.Get, HomeRoot: b.server.HomeRoot,
		Place: func(*browse.Caller) *browse.Place { return &browse.Place{} },
		Lookup: func(ticket string) *browse.Caller {
			c := m.ByTicket(ticket)
			if c == nil {
				return nil
			}
			return &browse.Caller{BotID: c.BotID, ChatID: c.ID, Unattended: c.Unattended, RunDone: c.RunDone, Note: c.Note}
		}}
	b.server.Browser, m.Browser, m.OnEnd = svc, true, svc.Close
	b.tools = httptest.NewServer(svc.Handler())
	t.Cleanup(b.tools.Close)
	return b
}

// tool plays the bot's extension: one call of the browser tool.
func (b *browserEnv) tool(ticket string) (int, string) {
	req, _ := http.NewRequest("POST", b.tools.URL+"/tools/browser", strings.NewReader(`{"action":"click","ref":9}`))
	req.Header.Set("X-Assistants-Ticket", ticket)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		b.t.Error(err)
		return 0, ""
	}
	defer resp.Body.Close()
	var reply browse.Reply
	_ = json.NewDecoder(resp.Body).Decode(&reply)
	return resp.StatusCode, reply.Text
}

// running starts a run in a new chat of a bot with the browser and
// returns the chat, its stream and the ticket its pi was started with.
func (b *browserEnv) running() (bots.Bot, sessions.Info, *stream, string) {
	b.t.Helper()
	var bot bots.Bot
	if code := b.do("POST", "/api/bots", map[string]any{"name": "Browser", "browser": true}, &bot); code != http.StatusCreated {
		b.t.Fatalf("create bot: %d", code)
	}
	var chat sessions.Info
	b.do("POST", "/api/bots/"+bot.ID+"/chats", nil, &chat)
	s := b.stream(bot.ID, chat.ID, "")
	s.until("the opening record", isType("history"))
	s.send(map[string]any{"type": "prompt", "text": "hold", "client_id": "c1"})
	s.until("the run", event("agent_start"))
	// The ticket is what the chat's pi was started with.
	for {
		select {
		case sp := <-b.spawns:
			if sp.Ticket != "" {
				return bot, chat, s, sp.Ticket
			}
		case <-time.After(3 * time.Second):
			b.t.Fatal("no pi was started with a ticket")
		}
	}
}

func TestAllConfirmationsRouteExists(t *testing.T) {
	e := newEnv(t)
	var out struct {
		Confirmations []json.RawMessage `json:"confirmations"`
	}
	if code := e.do("GET", "/api/confirmations", nil, &out); code != http.StatusOK || out.Confirmations == nil {
		t.Fatalf("all confirmations: %d %+v", code, out)
	}
}

func TestInfoSaysWhetherThereIsABrowser(t *testing.T) {
	e := newEnv(t)
	e.server.BrowserOff = "This server has no browser: ASSISTANTS_BROWSER_URL is not set."
	var info struct {
		Browser bool
		Reason  string `json:"browser_reason"`
		Vault   bool
	}
	e.do("GET", "/api/info", nil, &info)
	if info.Browser || info.Reason != e.server.BrowserOff || info.Vault {
		t.Errorf("without a browser: %+v", info)
	}
	b := newBrowserEnv(t)
	b.do("GET", "/api/info", nil, &info)
	if !info.Browser || !info.Vault {
		t.Errorf("with a browser: %+v", info)
	}
}

// The whole round: the tool call waits, the question goes out on the
// chat's stream, a signed-in client answers over REST, the daemon hears
// yes, and the tool call returns.
func TestConfirmationOverStreamAndREST(t *testing.T) {
	b := newBrowserEnv(t)
	bot, chat, s, ticket := b.running()
	base := "/api/bots/" + bot.ID + "/chats/" + chat.ID + "/confirmations"
	result := make(chan string, 1)
	go func() {
		_, text := b.tool(ticket)
		result <- text
	}()
	rec := s.until("the question", event("browser_confirm"))
	var ask struct {
		ID, Kind, Text string
		Requests       []struct{ Origin, Path, Method string }
		Expires        time.Time `json:"expires_at"`
		Seconds        int       `json:"expires_in_seconds"`
	}
	if err := json.Unmarshal(rec.Event, &ask); err != nil {
		t.Fatal(err)
	}
	if ask.ID == "" || ask.Kind != "submit" || !strings.Contains(ask.Text, "https://example.org/form") || len(ask.Requests) != 1 ||
		ask.Requests[0].Origin != "https://example.org" || ask.Seconds != 110 || time.Until(ask.Expires) < time.Minute {
		t.Errorf("the question: %+v", ask)
	}
	if strings.Contains(string(rec.Event), "daemon-token-of-the-hold") {
		t.Error("the daemon's token is in the event")
	}
	var list struct{ Confirmations []struct{ ID, Text string } }
	if b.do("GET", base, nil, &list); len(list.Confirmations) != 1 || list.Confirmations[0].ID != ask.ID {
		t.Errorf("the list: %+v", list)
	}
	var raw struct {
		Confirmations []map[string]json.RawMessage `json:"confirmations"`
	}
	if b.do("GET", base, nil, &raw); len(raw.Confirmations) != 1 {
		t.Fatalf("the raw list: %+v", raw)
	}
	if _, changed := raw.Confirmations[0]["bot_id"]; changed {
		t.Error("the per-chat list now carries the bot")
	}
	if _, changed := raw.Confirmations[0]["chat_id"]; changed {
		t.Error("the per-chat list now carries the chat")
	}
	var all struct {
		Confirmations []struct {
			ID       string `json:"id"`
			BotID    string `json:"bot_id"`
			ChatID   string `json:"chat_id"`
			Text     string `json:"text"`
			Requests []struct {
				Origin string `json:"origin"`
			} `json:"requests"`
		} `json:"confirmations"`
	}
	if code := b.do("GET", "/api/confirmations", nil, &all); code != http.StatusOK || len(all.Confirmations) != 1 {
		t.Fatalf("the all-chats list: %d %+v", code, all)
	}
	one := all.Confirmations[0]
	if one.ID != ask.ID || one.BotID != bot.ID || one.ChatID != chat.ID || !strings.Contains(one.Text, "https://example.org/form") ||
		len(one.Requests) != 1 || one.Requests[0].Origin != "https://example.org" {
		t.Errorf("the all-chats question: %+v", one)
	}
	req, _ := http.NewRequest("GET", b.srv.URL+"/api/confirmations", nil)
	if resp, _ := http.DefaultClient.Do(req); resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("the all-chats list without the password: %d", resp.StatusCode)
	}
	// Nothing but a signed-in client's plain yes or no is an answer.
	req, _ = http.NewRequest("POST", b.srv.URL+base+"/"+ask.ID, strings.NewReader(`{"answer":"yes"}`))
	if resp, _ := http.DefaultClient.Do(req); resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("an answer without the password: %d", resp.StatusCode)
	}
	var fail struct{ Code string }
	if code := b.do("POST", base+"/"+ask.ID, map[string]string{"answer": "maybe"}, nil); code != http.StatusBadRequest {
		t.Errorf("answer maybe: %d", code)
	}
	if code := b.do("POST", base+"/no-such-id", map[string]string{"answer": "yes"}, &fail); code != http.StatusNotFound || fail.Code != "confirmation_gone" {
		t.Errorf("an unknown id: %d %+v", code, fail)
	}
	select {
	case text := <-result:
		t.Fatalf("the tool call returned before the answer: %q", text)
	default:
	}
	if code := b.do("POST", base+"/"+ask.ID, map[string]string{"answer": "yes"}, nil); code != http.StatusOK {
		t.Fatalf("answer: %d", code)
	}
	text := <-result
	if !strings.Contains(text, "confirmed. The form was sent.") || !strings.Contains(text, "Page: Thank you") {
		t.Errorf("the tool's result: %q", text)
	}
	closed := s.until("the end of the question", event("browser_confirm_closed"))
	if !strings.Contains(string(closed.Event), `"answer":"yes"`) || !strings.Contains(string(closed.Event), ask.ID) {
		t.Errorf("closed: %s", closed.Event)
	}
	if code := b.do("POST", base+"/"+ask.ID, map[string]string{"answer": "no"}, &fail); code != http.StatusNotFound {
		t.Errorf("a second answer: %d", code)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.confirms) != 1 || b.confirms[0] != "yes" {
		t.Errorf("the daemon heard: %v", b.confirms)
	}
}

// A client that connects while the question is up gets it too: it is
// part of the run's replay.
func TestConfirmationReachesALateClient(t *testing.T) {
	b := newBrowserEnv(t)
	bot, chat, s, ticket := b.running()
	done := make(chan struct{})
	go func() { b.tool(ticket); close(done) }()
	s.until("the question", event("browser_confirm"))
	late := b.stream(bot.ID, chat.ID, "")
	rec := late.until("the question, replayed", event("browser_confirm"))
	var ask struct{ ID string }
	_ = json.Unmarshal(rec.Event, &ask)
	// Deleting the chat ends the question, the wait and the context.
	if code := b.do("DELETE", "/api/bots/"+bot.ID+"/chats/"+chat.ID, nil, nil); code != http.StatusOK {
		t.Fatalf("delete: %d", code)
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the tool call still waits after its chat was deleted")
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		b.mu.Lock()
		closed, answers := append([]string(nil), b.closed...), append([]string(nil), b.confirms...)
		b.mu.Unlock()
		if len(closed) == 1 && closed[0] == chat.ID && len(answers) == 1 && answers[0] == "no" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("after the delete: closed %v, answers %v", closed, answers)
		}
		time.Sleep(20 * time.Millisecond)
	}
	// The ticket died with the chat.
	if code, _ := b.tool(ticket); code != http.StatusUnauthorized {
		t.Errorf("a call with the ticket of a deleted chat: %d", code)
	}
}

// The bot's fields: on and "ask" unless said otherwise, and only what
// is a policy, a host name or an id is stored.
func TestBotBrowserFields(t *testing.T) {
	e := newEnv(t)
	b := e.bot("Ada")
	if !b.Browser || b.BrowserSubmit != "ask" || len(b.BrowserDomains) != 0 || len(b.Vault) != 0 {
		t.Fatalf("a new bot: %+v", b.Browsing)
	}
	var off bots.Bot
	if code := e.do("POST", "/api/bots", map[string]any{"name": "Offline", "browser": false}, &off); code != 201 || off.Browser {
		t.Fatal("ignored explicit opt-out")
	}
	path := "/api/bots/" + b.ID
	patch := map[string]any{"browser": true, "browser_submit": "allow-domains", "browser_domains": []string{" Example.org ", "example.org"},
		"vault": []string{"aaaaaaaa-0000-4000-8000-000000000001"}}
	if code := e.do("PATCH", path, patch, &b); code != http.StatusOK || !b.Browser || b.BrowserSubmit != "allow-domains" ||
		len(b.BrowserDomains) != 1 || b.BrowserDomains[0] != "example.org" || len(b.Vault) != 1 {
		t.Fatalf("patched: %d %+v", code, b.Browsing)
	}
	for _, bad := range []map[string]any{{"browser_submit": "never"}, {"browser_domains": []string{"https://example.org/x"}}, {"vault": []string{"../x"}}} {
		if code := e.do("PATCH", path, bad, nil); code != http.StatusBadRequest {
			t.Errorf("%v: %d", bad, code)
		}
	}
	// A copy is a template: the saved logins do not come with it.
	var dup bots.Bot
	if e.do("POST", path+"/duplicate", nil, &dup); !dup.Browser || len(dup.Vault) != 0 {
		t.Errorf("the copy: %+v", dup.Browsing)
	}
}

// The vault over REST: passwords go in and never come out.
func TestVaultRoutes(t *testing.T) {
	b := newBrowserEnv(t)
	const password = "lovelace-1815-never-shown"
	var entry vault.Info
	raw := b.raw("POST", "/api/vault", map[string]any{"label": "Gazette", "origins": []string{"https://Example.org/login"},
		"username": "ada", "password": password, "notes": "members"})
	if err := json.Unmarshal(raw, &entry); err != nil || entry.ID == "" || entry.Origins[0] != "https://example.org" || entry.Username != "ada" {
		t.Fatalf("created: %s", raw)
	}
	all := string(raw)
	all += string(b.raw("GET", "/api/vault", nil))
	all += string(b.raw("PUT", "/api/vault/"+entry.ID, map[string]any{"label": "Rila Gazette"}))
	all += string(b.raw("GET", "/api/vault/"+entry.ID, nil)) // no such route
	all += string(b.raw("GET", "/api/vault/"+entry.ID+"/reveal", nil))
	if strings.Contains(all, password) || strings.Contains(all, `"password"`) {
		t.Errorf("an answer of the vault routes holds a password: %s", all)
	}
	if !strings.Contains(all, "Rila Gazette") {
		t.Errorf("the update is not in the answers: %s", all)
	}
	if pw, _ := b.server.Vault.Secret(entry.ID); pw != password {
		t.Errorf("the update without a password changed it: %q", pw)
	}
	if code := b.do("POST", "/api/vault", map[string]any{"label": "x", "origins": []string{"ftp://x.test"}, "password": "p"}, nil); code != http.StatusBadRequest {
		t.Errorf("a bad site: %d", code)
	}
	// A password under four characters is not kept: it could not be blotted
	// out of what the model sees. The reason is the server's sentence.
	for _, body := range []map[string]any{
		{"label": "x", "origins": []string{"https://a.test"}, "password": "abc"},
	} {
		var refused map[string]string
		if code := b.do("POST", "/api/vault", body, &refused); code != http.StatusBadRequest || !strings.Contains(refused["error"], "at least 4 characters") {
			t.Errorf("a short password: %d %q", code, refused)
		}
	}
	// Deleting a login takes it off the bots that had it.
	bot := b.bot("Ada")
	b.do("PATCH", "/api/bots/"+bot.ID, map[string]any{"vault": []string{entry.ID}}, nil)
	if code := b.do("DELETE", "/api/vault/"+entry.ID, nil, nil); code != http.StatusOK {
		t.Fatalf("delete: %d", code)
	}
	if b.do("GET", "/api/bots/"+bot.ID, nil, &bot); len(bot.Vault) != 0 {
		t.Errorf("the bot still names the deleted login: %v", bot.Vault)
	}
	if code := b.do("DELETE", "/api/vault/"+entry.ID, nil, nil); code != http.StatusNotFound {
		t.Errorf("a second delete: %d", code)
	}
	// Not without the password of the server.
	if resp, _ := http.Get(b.srv.URL + "/api/vault"); resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("the vault without credentials: %d", resp.StatusCode)
	}
}

// raw is do that returns the answer's bytes.
func (e *env) raw(method, path string, body any) []byte {
	e.t.Helper()
	var rd io.Reader
	if body != nil {
		data, _ := json.Marshal(body)
		rd = bytes.NewReader(data)
	}
	req, _ := http.NewRequest(method, e.srv.URL+path, rd)
	req.Header.Set("X-Assistants-Token", testToken)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	return data
}
