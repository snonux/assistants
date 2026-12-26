// Package daemon wires the server together from its environment: the
// API and web UI for the clients, the LLM proxy for the agent
// container, and the manager of the bots' chats. It lives here, not in
// cmd/assistantsd, so that main.go stays a few lines.
package daemon

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
	_ "time/tzdata" // ASSISTANTS_TZ must resolve whatever the image ships

	"git.buetow.org/assistants/internal/api"
	"git.buetow.org/assistants/internal/auth"
	"git.buetow.org/assistants/internal/bots"
	"git.buetow.org/assistants/internal/chats"
	"git.buetow.org/assistants/internal/devices"
	"git.buetow.org/assistants/internal/groupchat"
	"git.buetow.org/assistants/internal/journal"
	"git.buetow.org/assistants/internal/llmproxy"
	"git.buetow.org/assistants/internal/oura"
	"git.buetow.org/assistants/internal/runner"
	"git.buetow.org/assistants/internal/schedules"
	"git.buetow.org/assistants/internal/sessions"
	"git.buetow.org/assistants/internal/shares"
	"git.buetow.org/assistants/internal/skeleton"
	"git.buetow.org/assistants/internal/uploads"
	"git.buetow.org/assistants/web"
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

func envFloat(name string, fallback float64) float64 {
	if f, err := strconv.ParseFloat(os.Getenv(name), 64); err == nil && f >= 0 {
		return f
	}
	return fallback
}

// minPassword is the shortest password the server starts with. Guesses
// are throttled (package auth), which is what makes this length enough.
const minPassword = 12

// Run starts the server and returns when it stops or cannot start.
func Run() error {
	// One secret opens the API. ASSISTANTS_TOKEN is its older name.
	token := env("ASSISTANTS_PASSWORD", os.Getenv("ASSISTANTS_TOKEN"))
	if len(token) < minPassword {
		return fmt.Errorf("ASSISTANTS_PASSWORD must be set to at least %d characters", minPassword)
	}
	home, config := env("ASSISTANTS_HOME", "/home/agent"), env("ASSISTANTS_CONFIG", "/config")
	if err := skeleton.Sync(env("ASSISTANTS_SKELETON", "/usr/share/assistants/agent"), config); err != nil {
		return err
	}
	proxyListen := env("ASSISTANTS_PROXY_LISTEN", "127.0.0.1:8081")
	limits := dailyLimits()
	proxy, err := newProxy(config, proxyListen, limits)
	if err != nil {
		return err
	}
	rc := &runner.Client{Socket: env("ASSISTANTS_RUNNER_SOCKET", "/run/assistants/runner.sock")}
	srv, manager, err := newAPI(token, home, config, proxy, limits, rc)
	if err != nil {
		return err
	}
	if dir := os.Getenv("ASSISTANTS_JOURNAL_DIR"); dir != "" {
		if err := privateJournal(dir, home, config, filepath.Dir(rc.Socket), env("ASSISTANTS_TEMP", "/run/assistants-temp")); err != nil {
			return err
		}
		j, err := journal.Open(dir)
		if err != nil {
			return err
		}
		defer j.Close()
		manager.Journal, srv.Journal = j, j
	}
	srv.Oura = oura.Open(filepath.Join(config, "oura"))
	newTemp(srv, manager, rc)
	if err := newBrowser(srv, manager, proxy, rc, config, home); err != nil {
		return err
	}
	stopMCP, err := newMCP(srv.Bots, manager, proxy)
	if err != nil {
		return err
	}
	defer stopMCP()
	// Put the ticket and UID checks in front of the tool routes.
	newTools(srv, manager, proxy, proxyListen)
	if srv.Schedules, err = newScheduler(config, srv, proxy); err != nil {
		return err
	}
	return serve(srv, manager, proxy, proxyListen, rc)
}

// serve runs the two listeners and the background work until a signal
// or a listener's error, then lets the chats finish.
func serve(srv *api.Server, manager *chats.Manager, proxy *llmproxy.Proxy, proxyListen string, rc *runner.Client) error {
	// Set once the runner answers and the starter bot exists; clients
	// show "setting up" until then.
	ready := &atomic.Bool{}
	srv.Ready = ready.Load
	// The proxy listens on loopback only: the agent container shares
	// the pod's network namespace, nothing outside the pod does.
	proxySrv := &http.Server{Addr: proxyListen, Handler: proxy}
	apiSrv := &http.Server{Addr: env("ASSISTANTS_LISTEN", ":8080"), Handler: srv.Handler(), ReadHeaderTimeout: 10 * time.Second}
	errc := make(chan error, 3)
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	endSync, err := startReplication(ctx, srv, errc)
	if err != nil {
		return err
	}
	defer endSync()
	go func() { errc <- proxySrv.ListenAndServe() }()
	go func() { errc <- apiSrv.ListenAndServe() }()
	background(ctx, srv, manager, rc, ready)
	log.Printf("assistantsd: API on %s, LLM proxy on %s", apiSrv.Addr, proxySrv.Addr)
	if model := proxy.Images().Model; model != "" {
		log.Printf("assistantsd: pictures are made with %s", model)
	}

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGTERM, syscall.SIGINT)
	select {
	case err := <-errc:
		return err
	case <-sig:
	}
	// pi processes get their stdin closed, which is how pi is asked to
	// finish writing its session file.
	stop()
	manager.Shutdown()
	if manager.Temp != nil && tempWiped.Load() {
		// The temporary chats end with the server. Best effort: a pi
		// that is still leaving may write once more, and a server that
		// is killed never gets here. The wipe at the next start is the
		// one that counts.
		_ = rc.WipeTemp()
	}
	shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = apiSrv.Shutdown(shutdown)
	return nil
}

// background starts what runs beside the listeners: the starter bot,
// the scheduler, and the sweeps.
func background(ctx context.Context, srv *api.Server, manager *chats.Manager, rc *runner.Client, ready *atomic.Bool) {
	go func() {
		seed(srv.Bots, starterModel(srv.Providers), ready)
		// Only now: a run needs the runner, and one that is due at the
		// very start must not fail because the other container is
		// still coming up.
		if !srv.Passive {
			srv.Schedules.Start(ctx, scheduleInterval)
		}
	}()
	go sweep(manager, srv.Shares)
	if srv.Browser != nil {
		go reconcileBrowsers(ctx, srv.Browser, srv.Bots)
	}
	if manager.Temp != nil {
		go wipeTemp(rc)
		go sweepTemp(manager)
	}
}

// dailyLimits are the caps of the model proxy, also shown to clients.
// 0 switches one off.
func dailyLimits() llmproxy.Limits {
	return llmproxy.Limits{
		Requests: envInt("ASSISTANTS_DAILY_REQUESTS", 3000),
		Tokens:   envInt("ASSISTANTS_DAILY_TOKENS", 30_000_000),
		CostUSD:  envFloat("ASSISTANTS_MAX_COST_USD", 5),
		Images:   envInt("ASSISTANTS_MAX_IMAGES", 20),
	}
}

// DefaultImageModel makes the bots' pictures unless ASSISTANTS_IMAGE_MODEL
// names another OpenRouter model: the cheapest one that made good
// pictures when this was written (about 3 cents and 4 seconds each).
const DefaultImageModel = "google/gemini-3.1-flash-lite-image"

// imageModel is the configured image model; "" when pictures are
// switched off (the variable set to nothing, or to "off").
func imageModel() string {
	model, set := os.LookupEnv("ASSISTANTS_IMAGE_MODEL")
	if !set {
		return DefaultImageModel
	}
	if model = strings.TrimSpace(model); strings.EqualFold(model, "off") {
		return ""
	}
	return model
}

// scheduleInterval is how often the scheduler looks for due tasks.
// Clock times are to the minute, so a run starts within half of one.
const scheduleInterval = 20 * time.Second

// newScheduler opens the schedules on the config volume (which the bots
// cannot write: only the owner makes tasks) and wires them to the chats.
// ASSISTANTS_TZ is the zone their clock times are meant in.
func newScheduler(config string, srv *api.Server, proxy *llmproxy.Proxy) (*schedules.Scheduler, error) {
	name := env("ASSISTANTS_TZ", "UTC")
	loc, err := time.LoadLocation(name)
	if err != nil {
		return nil, fmt.Errorf("ASSISTANTS_TZ: %q is not a time zone like Europe/Sofia: %w", name, err)
	}
	store, err := schedules.Open(filepath.Join(config, "schedules.json"), loc)
	if err != nil {
		return nil, err
	}
	// A run counts against the day's caps like any chat; at a cap it is
	// skipped instead of started and failed. The money cap only stops
	// the models that are billed per request.
	budget := func(botID string) string {
		bot, err := srv.Bots.Get(botID)
		if err != nil {
			return ""
		}
		return proxy.Budget(strings.HasPrefix(bot.Model, "openrouter/"))
	}
	timeout := time.Duration(envInt("ASSISTANTS_SCHEDULE_TIMEOUT_MINUTES", 15)) * time.Minute
	return schedules.NewScheduler(store, srv.ScheduleDeps(budget), timeout), nil
}

func newProxy(config, listen string, limits llmproxy.Limits) (*llmproxy.Proxy, error) {
	state := filepath.Join(config, "state")
	if err := os.MkdirAll(state, 0o755); err != nil {
		return nil, err
	}
	searchURLs, err := webSearchEndpoints(os.Getenv("ASSISTANTS_WEB_SEARCH_URL"))
	if err != nil {
		return nil, err
	}
	cfg := llmproxy.Config{
		SearchURLs:    searchURLs,
		OpenRouterKey: os.Getenv("OPENROUTER_API_KEY"),
		OllamaKey:     os.Getenv("OLLAMA_API_KEY"),
		StateFile:     filepath.Join(state, "usage.json"),
		Limits:        limits,
		// The models pi is configured with are the only ones the proxy
		// forwards; requests must be addressed to the proxy's own
		// loopback address (see llmproxy/guard.go).
		ModelsFile: filepath.Join(config, "pi", "models.json"),
		Hosts:      llmproxy.Hosts(listen),
		ImageModel: imageModel(),
	}
	if cfg.OpenRouterKey == "" && cfg.OllamaKey == "" {
		log.Print("assistantsd: neither OPENROUTER_API_KEY nor OLLAMA_API_KEY is set: the bots cannot answer")
	}
	return llmproxy.New(cfg), nil
}

// webSearchEndpoints reads the search services, separated by spaces: the
// first is used until it fails, then the next (llmproxy/websearch.go).
func webSearchEndpoints(raw string) ([]*url.URL, error) {
	var out []*url.URL
	for _, one := range strings.Fields(raw) {
		u, err := webSearchEndpoint(one)
		if err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, nil
}

// webSearchEndpoint checks one of them. The only query it may have is
// SearXNG's "engines", so that one SearXNG serves as several services;
// a key in the address would end up in the log.
func webSearchEndpoint(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" ||
		u.User != nil || !onlyEngines(u) || u.Fragment != "" {
		return nil, errors.New("ASSISTANTS_WEB_SEARCH_URL must be HTTP(S) search endpoints, separated by spaces, without credentials, fragment, or a query other than ?engines=")
	}
	return u, nil
}

func onlyEngines(u *url.URL) bool {
	if u.RawQuery == "" {
		return !u.ForceQuery
	}
	q, err := url.ParseQuery(u.RawQuery)
	return err == nil && len(q) == 1 && len(q["engines"]) == 1 && q.Get("engines") != ""
}

func newAPI(token, home, config string, proxy *llmproxy.Proxy, limits llmproxy.Limits, rc *runner.Client) (*api.Server, *chats.Manager, error) {
	// The home is opened as a root: every path the server reads there
	// is resolved inside it, whatever symlinks the agent creates.
	root, err := os.OpenRoot(home)
	if err != nil {
		return nil, nil, err
	}
	botStore, err := bots.NewStore(config, rc)
	if err != nil {
		return nil, nil, err
	}
	sessionStore := sessions.NewStore(root)
	// A message sent as "/nutrition" is given to the clients as typed,
	// not as the template text pi made of it: from the same files pi
	// expands with.
	sessions.UseTemplates(filepath.Join(config, "prompts"))
	// The path the bots see the home at; the same in both containers
	// unless a local run says otherwise.
	uploadStore := uploads.NewStore(root, rc, env("ASSISTANTS_AGENT_HOME", home))
	manager := chats.NewManager(chats.RunnerSpawner{Client: rc}, botStore, sessionStore, uploadStore.Attach)
	// Each bot gets its own copy of what is attached to its chats: it
	// runs as a Linux user of its own and reads no other's files.
	manager.AttachFor = func(botID string) chats.Attach { return uploadStore.AttachFor(botID) }
	manager.Acks = chats.OpenAckLog(filepath.Join(config, "state", "acks.json"))
	manager.MaxProcs = int(envInt("ASSISTANTS_MAX_PROCS", 5))
	// What the bots are offered, decided here and passed to the
	// extension through the runner: the picture tool only where the
	// server can make pictures, and the source cap of /deepresearch.
	manager.Images = proxy.Images().Enabled
	manager.ResearchSources = int(min(max(envInt("ASSISTANTS_RESEARCH_SOURCES", 25), 1), 200))
	srv := &api.Server{
		Auth: auth.New(token), Bots: botStore, Sessions: sessionStore, Chats: manager, Uploads: uploadStore,
		Home: rc, HomeRoot: root, Config: config, UsageProxy: proxy, Usage: proxy.Usage, Web: web.Static(), Scripts: web.Scripts(),
		Limits:          limits,
		Pictures:        proxy,
		DirectKey:       os.Getenv("OPENROUTER_API_KEY"),
		DeviceProxyCIDR: os.Getenv("ASSISTANTS_DEVICE_PROXY_CIDR"),
		DeviceProxyHost: os.Getenv("ASSISTANTS_DEVICE_PROXY_HOST"),
		AgentHome:       env("ASSISTANTS_AGENT_HOME", home),
		PublicURL:       os.Getenv("ASSISTANTS_PUBLIC_URL"),
		Providers:       map[string]bool{"ollama": os.Getenv("OLLAMA_API_KEY") != "", "openrouter": os.Getenv("OPENROUTER_API_KEY") != ""},
	}
	manager.Vision = srv.HasVision
	srv.GroupChat = groupchat.Open(filepath.Join(config, "group-chat.json"), manager.GroupReply, manager.TempOff)
	manager.OnChange, srv.GroupChat.OnChange = srv.Changes.Chats, srv.Changes.Group
	srv.BotUsers = botUsers(rc)
	if srv.Shares, err = shareStore(config); err != nil {
		return nil, nil, err
	}
	// Now, not at the first request: chats answered before this moment
	// start as read.
	srv.LoadReadMarks()
	return srv, manager, nil
}

// shareStore opens the public links' store on the config volume, which
// the bots cannot write. ASSISTANTS_SHARES=off leaves it out: no share
// can be made and every link answers 404 (the files stay).
func shareStore(config string) (*shares.Store, error) {
	if strings.EqualFold(os.Getenv("ASSISTANTS_SHARES"), "off") {
		return nil, nil
	}
	return shares.New(filepath.Join(config, "shares"))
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

// sweep stops idle processes and removes expired shares, every minute.
func sweep(m *chats.Manager, sh *shares.Store) {
	for range time.Tick(time.Minute) {
		m.Sweep()
		if sh != nil {
			sh.Sweep()
		}
	}
}

func DeviceCommand(args []string) error {
	return devices.Open(env("ASSISTANTS_CONFIG", "/config")).Command(args)
}
