// assistantsd is the server: the API and web UI for the clients, the
// LLM proxy for the agent container, and the manager of the bots'
// chats. It holds the secrets (API keys, app token); the bots run in
// the other container and reach it only through the proxy and the
// runner socket.
package main

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/snonux/assistants/internal/api"
	"github.com/snonux/assistants/internal/auth"
	"github.com/snonux/assistants/internal/bots"
	"github.com/snonux/assistants/internal/chats"
	"github.com/snonux/assistants/internal/llmproxy"
	"github.com/snonux/assistants/internal/runner"
	"github.com/snonux/assistants/internal/sessions"
	"github.com/snonux/assistants/internal/skeleton"
	"github.com/snonux/assistants/internal/uploads"
	"github.com/snonux/assistants/web"
)

func env(name, fallback string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return fallback
}

func envInt(name string, fallback int64) int64 {
	if n, err := strconv.ParseInt(os.Getenv(name), 10, 64); err == nil {
		return n
	}
	return fallback
}

func main() {
	log.SetFlags(0)
	if err := run(); err != nil {
		log.Fatalf("assistantsd: %v", err)
	}
}

// minPassword is the shortest password the server starts with. Guesses
// are throttled (package auth), which is what makes this length enough.
const minPassword = 12

func run() error {
	// One secret opens the API. ASSISTANTS_TOKEN is its older name.
	token := env("ASSISTANTS_PASSWORD", os.Getenv("ASSISTANTS_TOKEN"))
	if len(token) < minPassword {
		return fmt.Errorf("ASSISTANTS_PASSWORD must be set to at least %d characters", minPassword)
	}
	home, config := env("ASSISTANTS_HOME", "/home/agent"), env("ASSISTANTS_CONFIG", "/config")
	if err := skeleton.Sync(env("ASSISTANTS_SKELETON", "/usr/share/assistants/agent"), config); err != nil {
		return err
	}
	proxy, err := newProxy(config)
	if err != nil {
		return err
	}
	srv, manager, err := newAPI(token, home, config, proxy)
	if err != nil {
		return err
	}
	// Set once the runner answers and the starter bot exists; clients
	// show "setting up" until then.
	ready := &atomic.Bool{}
	srv.Ready = ready.Load
	// The proxy listens on loopback only: the agent container shares
	// the pod's network namespace, nothing outside the pod does.
	proxySrv := &http.Server{Addr: env("ASSISTANTS_PROXY_LISTEN", "127.0.0.1:8081"), Handler: proxy}
	apiSrv := &http.Server{Addr: env("ASSISTANTS_LISTEN", ":8080"), Handler: srv.Handler(), ReadHeaderTimeout: 10 * time.Second}
	errc := make(chan error, 2)
	go func() { errc <- proxySrv.ListenAndServe() }()
	go func() { errc <- apiSrv.ListenAndServe() }()
	go seed(srv.Bots, starterModel(srv.Providers), ready)
	go sweep(manager)
	log.Printf("assistantsd: API on %s, LLM proxy on %s", apiSrv.Addr, proxySrv.Addr)

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGTERM, syscall.SIGINT)
	select {
	case err := <-errc:
		return err
	case <-sig:
	}
	// pi processes get their stdin closed, which is how pi is asked to
	// finish writing its session file.
	manager.Shutdown()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = apiSrv.Shutdown(ctx)
	return nil
}

func newProxy(config string) (*llmproxy.Proxy, error) {
	state := filepath.Join(config, "state")
	if err := os.MkdirAll(state, 0o755); err != nil {
		return nil, err
	}
	cfg := llmproxy.Config{
		OpenRouterKey: os.Getenv("OPENROUTER_API_KEY"),
		OllamaKey:     os.Getenv("OLLAMA_API_KEY"),
		StateFile:     filepath.Join(state, "usage.json"),
		Limits: llmproxy.Limits{
			Requests: envInt("ASSISTANTS_DAILY_REQUESTS", 3000),
			Tokens:   envInt("ASSISTANTS_DAILY_TOKENS", 30_000_000),
		},
	}
	if cfg.OpenRouterKey == "" && cfg.OllamaKey == "" {
		log.Print("assistantsd: neither OPENROUTER_API_KEY nor OLLAMA_API_KEY is set: the bots cannot answer")
	}
	return llmproxy.New(cfg), nil
}

func newAPI(token, home, config string, proxy *llmproxy.Proxy) (*api.Server, *chats.Manager, error) {
	// The home is opened as a root: every path the server reads there
	// is resolved inside it, whatever symlinks the agent creates.
	root, err := os.OpenRoot(home)
	if err != nil {
		return nil, nil, err
	}
	rc := &runner.Client{Socket: env("ASSISTANTS_RUNNER_SOCKET", "/run/assistants/runner.sock")}
	botStore, err := bots.NewStore(config, rc)
	if err != nil {
		return nil, nil, err
	}
	sessionStore := sessions.NewStore(root)
	// The path the bots see the home at; the same in both containers
	// unless a local run says otherwise.
	uploadStore := uploads.NewStore(root, rc, env("ASSISTANTS_AGENT_HOME", home))
	manager := chats.NewManager(chats.RunnerSpawner{Client: rc}, botStore, sessionStore, uploadStore.Attach)
	manager.MaxProcs = int(envInt("ASSISTANTS_MAX_PROCS", 5))
	srv := &api.Server{
		Auth: auth.New(token), Bots: botStore, Sessions: sessionStore, Chats: manager, Uploads: uploadStore,
		Home: rc, HomeRoot: root, Config: config, Usage: proxy.Usage, Web: web.Static(), Scripts: web.Scripts(),
		Limits: llmproxy.Limits{
			Requests: envInt("ASSISTANTS_DAILY_REQUESTS", 3000),
			Tokens:   envInt("ASSISTANTS_DAILY_TOKENS", 30_000_000),
		},
		Providers: map[string]bool{"ollama": os.Getenv("OLLAMA_API_KEY") != "", "openrouter": os.Getenv("OPENROUTER_API_KEY") != ""},
	}
	manager.Vision = srv.HasVision
	return srv, manager, nil
}

// starterModel is the first bot's model: one of a provider the server
// has a key for. Never a simulated (deliberately slow) one.
func starterModel(providers map[string]bool) string {
	if !providers["ollama"] && providers["openrouter"] {
		return "openrouter/qwen/qwen4-35b-a3b"
	}
	return bots.DefaultModel
}

// seed creates the starter bot of a fresh install. It needs the runner
// (to make the bot's directory), which may come up after the server.
func seed(store *bots.Store, model string, ready *atomic.Bool) {
	for i := 0; ; i++ {
		err := store.Seed(model)
		if err == nil {
			ready.Store(true)
			return
		}
		if i%10 == 0 {
			log.Printf("assistantsd: waiting for the runner: %v", err)
		}
		time.Sleep(time.Second)
	}
}

func sweep(m *chats.Manager) {
	for range time.Tick(time.Minute) {
		m.Sweep()
	}
}
