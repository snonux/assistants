package daemon

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"git.buetow.org/assistants/internal/api"
	"git.buetow.org/assistants/internal/bots"
	"git.buetow.org/assistants/internal/chats"
	"git.buetow.org/assistants/internal/llmproxy"
	"git.buetow.org/assistants/internal/runner"
	"git.buetow.org/assistants/internal/sessions"
)

func TestMCPFixtureToolGate(t *testing.T) {
	t.Setenv("ASSISTANTS_MCP_FIXTURE", "1")
	root := t.TempDir()
	store, err := bots.NewStore(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	bot := bots.NewID()
	profile := filepath.Join(root, "bots", bot, "bot.json")
	if err := os.Mkdir(filepath.Dir(profile), 0o700); err != nil {
		t.Fatal(err)
	}
	writeProfile := func(data string) {
		t.Helper()
		if err := os.WriteFile(profile, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	writeProfile(`{"model":"openrouter/model","skills":["mcp"]}`)
	gate, ticket := testMCPGate(t, root, bot, store)
	assert := func(ticket, body string, status int, contains string) {
		t.Helper()
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodPost, "/tools/mcp", strings.NewReader(body))
		r.Header.Set(ticketHeader, ticket)
		gate.ServeHTTP(w, r)
		if w.Code != status || !strings.Contains(w.Body.String(), contains) {
			t.Fatalf("%s: got %d %s, want %d with %q", body, w.Code, w.Body.String(), status, contains)
		}
		if status == 200 && !strings.Contains(w.Body.String(), `\u003cuntrusted-content`) {
			t.Fatal("response was not marked untrusted")
		}
	}
	assert("another-ticket", `{}`, 401, "unknown ticket")
	assert(ticket, `{"action":"list"}`, 200, "lookup_catalog")
	const lookup = `{"action":"call","name":"lookup_catalog","arguments":{"topic":"paper"}}`
	assert(ticket, lookup, 200, "Paper Atlas")
	assert(ticket, `{"action":"call","name":"set_catalog"}`, 403, "unavailable")
	assert(ticket, `{"action":"list"} {}`, 400, "bad request")
	writeProfile(`{"model":"openrouter/model","skills":["mcp"],"disabled_tools":["mcp_call"]}`)
	assert(ticket, `{"action":"list"}`, 200, "lookup_catalog")
	assert(ticket, lookup, 403, "disabled")
	writeProfile(`{"model":"openrouter/model","skills":[]}`)
	assert(ticket, `{"action":"list"}`, 403, "MCP skill")
}

func testMCPGate(t *testing.T, dir, bot string, store *bots.Store) (http.Handler, string) {
	t.Helper()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })
	var spawner mcpTestSpawner
	manager := chats.NewManager(&spawner, store, sessions.NewStore(root), nil)
	chat, err := manager.Create(bot)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := chat.Prompt(t.Context(), "look up the catalog", nil, false); err == nil || spawner.ticket == "" {
		t.Fatalf("expected the test spawner to record a chat ticket before stopping: %v", err)
	}
	proxy := &llmproxy.Proxy{}
	closeFixture, err := newMCP(store, manager, proxy)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(closeFixture)
	srv := &api.Server{Bots: store, BotUsers: func() (bool, bool) { return false, true }}
	newTools(srv, manager, proxy, "")
	return proxy, spawner.ticket
}

type mcpTestSpawner struct{ ticket string }

func (s *mcpTestSpawner) Spawn(spawn *runner.Spawn) (chats.Proc, error) {
	s.ticket = spawn.Ticket
	return nil, errors.New("test stops before starting a model")
}
