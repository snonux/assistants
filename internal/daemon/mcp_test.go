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
	store, bot, writeProfile := testToolBot(t, root)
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

func testToolBot(t *testing.T, dir string) (*bots.Store, string, func(string)) {
	t.Helper()
	store, err := bots.NewStore(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	bot := bots.NewID()
	profile := filepath.Join(dir, "bots", bot, "bot.json")
	if err := os.Mkdir(filepath.Dir(profile), 0o700); err != nil {
		t.Fatal(err)
	}
	return store, bot, func(data string) {
		t.Helper()
		if err := os.WriteFile(profile, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func testMCPGate(t *testing.T, dir, bot string, store *bots.Store) (http.Handler, string) {
	t.Helper()
	manager, ticket := testChatTicket(t, dir, bot, store)
	proxy := &llmproxy.Proxy{}
	closeFixture, err := newMCP(store, manager, proxy)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(closeFixture)
	srv := &api.Server{Bots: store, BotUsers: func() (bool, bool) { return false, true }}
	newTools(srv, manager, proxy, "")
	return proxy, ticket
}

func testChatTicket(t *testing.T, dir, bot string, store *bots.Store) (*chats.Manager, string) {
	t.Helper()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })
	var spawner ticketTestSpawner
	manager := chats.NewManager(&spawner, store, sessions.NewStore(root), nil)
	chat, err := manager.Create(bot)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := chat.Prompt(t.Context(), "look up the catalog", nil, false); err == nil || spawner.ticket == "" {
		t.Fatalf("expected the test spawner to record a chat ticket before stopping: %v", err)
	}
	return manager, spawner.ticket
}

type ticketTestSpawner struct{ ticket string }

func (s *ticketTestSpawner) Spawn(spawn *runner.Spawn) (chats.Proc, error) {
	s.ticket = spawn.Ticket
	return nil, errors.New("test stops before starting a model")
}

func TestRunReportsMCPFixtureStartupError(t *testing.T) {
	t.Setenv("ASSISTANTS_PASSWORD", "test-password-long-enough")
	t.Setenv("ASSISTANTS_HOME", t.TempDir())
	t.Setenv("ASSISTANTS_CONFIG", t.TempDir())
	t.Setenv("ASSISTANTS_SKELETON", t.TempDir())
	t.Setenv("ASSISTANTS_BROWSER_URL", "")
	t.Setenv("ASSISTANTS_VAULT_KEY", "")
	t.Setenv("ASSISTANTS_MCP_FIXTURE", "1")
	t.Setenv("ASSISTANTS_RUNNER_SOCKET", filepath.Join(t.TempDir(), "runner.sock"))
	t.Setenv("ASSISTANTS_TEMP", t.TempDir())
	t.Setenv("OPENROUTER_API_KEY", "")
	t.Setenv("OLLAMA_API_KEY", "")
	// If startup wrongly skips MCP, these listeners still fail without
	// binding a port or waiting for the test to time out.
	t.Setenv("ASSISTANTS_LISTEN", "127.0.0.1:-1")
	t.Setenv("ASSISTANTS_PROXY_LISTEN", "127.0.0.1:-1")
	missing := filepath.Join(t.TempDir(), "missing")
	t.Setenv("TMPDIR", missing)
	var pathErr *os.PathError
	if err := Run(); !errors.Is(err, os.ErrNotExist) || !errors.As(err, &pathErr) || pathErr.Path != missing {
		t.Fatalf("expected the fixture socket directory error, got %v", err)
	}
}
