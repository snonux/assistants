// Package api is the HTTP and websocket interface the three clients
// share: the web UI, the Android app and the terminal client.
package api

import (
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"git.buetow.org/assistants/internal/auth"
	"git.buetow.org/assistants/internal/bots"
	"git.buetow.org/assistants/internal/browse"
	"git.buetow.org/assistants/internal/changes"
	"git.buetow.org/assistants/internal/chats"
	"git.buetow.org/assistants/internal/groupchat"
	"git.buetow.org/assistants/internal/journal"
	"git.buetow.org/assistants/internal/llmproxy"
	"git.buetow.org/assistants/internal/oura"
	"git.buetow.org/assistants/internal/replica"
	"git.buetow.org/assistants/internal/runner"
	"git.buetow.org/assistants/internal/schedules"
	"git.buetow.org/assistants/internal/sessions"
	"git.buetow.org/assistants/internal/shares"
	"git.buetow.org/assistants/internal/uploads"
	"git.buetow.org/assistants/internal/vault"
	"git.buetow.org/assistants/internal/version"
)

// Home is what the API changes in the agent's home, through the runner.
type Home interface {
	Write(path string, data []byte) error
	Rename(from, to string) error
	Remove(path string) error
}

// Server holds what the handlers need.
type Server struct {
	FullSync  bool
	Sync      *replica.Sync
	MailRelay *replica.Relay
	memoryMu  sync.Mutex
	Journal   *journal.Journal
	Passive   bool
	DirectKey string `json:"-"`
	// The ingress whose word is taken for "this came over HTTPS": by its
	// network, by a name that is looked up (proxytrust.go), or both.
	DeviceProxyCIDR string
	DeviceProxyHost string
	AgentHome       string
	Auth            *auth.Auth
	Bots            *bots.Store
	Sessions        *sessions.Store
	Chats           *chats.Manager
	Uploads         *uploads.Store
	// TempUploads keeps the files of temporary chats; nil when the
	// server has no scratch for them.
	TempUploads *uploads.Scratch
	Home        Home
	HomeRoot    *os.Root // the agent's home, read-only
	Config      string   // the config volume
	UsageProxy  *llmproxy.Proxy
	Usage       func() llmproxy.Usage // today's LLM usage
	Limits      llmproxy.Limits       // the daily caps
	// Providers says which LLM providers have a key: "ollama", "openrouter".
	Providers map[string]bool
	// BotUsers reports whether the runner starts every bot under a
	// Linux user of its own, and whether it has said so yet.
	BotUsers func() (on, known bool)
	// Ready reports that the runner answers and the starter bot exists.
	Ready   func() bool
	Web     fs.FS // the web UI's page, styles and images
	Scripts fs.FS // its compiled scripts, served under /js/

	// Shares is the store of public links; nil switches them off.
	Shares *shares.Store
	// PublicURL is the address the server is reached at from outside,
	// for the links it hands out; empty when it does not know.
	PublicURL string

	// Schedules runs the bots' scheduled tasks.
	Schedules     *schedules.Scheduler
	ScheduleRelay replica.RelayHandler
	forwarded     sync.Map // schedule id -> pendingRun, until history syncs
	// Pictures makes pictures from prompts (the model proxy); nil when
	// the server has no way to.
	Pictures Pictures

	// Browser is the forwarder to the headless browser; nil when the
	// server has none, and BrowserOff then says why. Vault holds the
	// saved logins. See browser.go.
	Browser    *browse.Service
	BrowserOff string
	Vault      *vault.Store
	Oura       *oura.Client
	GroupChat  *groupchat.Room
	// Changes tells the clients which lists to load again; see events.go.
	Changes changes.Hub

	previews  previews   // generated avatars nobody has taken yet; see avatargen.go
	proxy     proxyAddrs // where DeviceProxyHost is right now
	read      readState  // the read marks; see read.go
	shareRate *auth.Rate // bounds the routes that need no password
}

// shareRequests is how many requests to the public share routes one
// source may make at once (a page, its data and its pictures); one more
// is earned every second after that.
const shareRequests = 120

// Handler returns the router. Only the login, the health check, the
// static UI and the three share routes are reachable without
// credentials; the UI holds no data, and a share only its snapshot.
func (s *Server) Handler() http.Handler {
	api := http.NewServeMux()
	s.botRoutes(api)
	s.journalRoutes(api)
	s.syncRoutes(api)
	s.chatRoutes(api)
	s.tempRoutes(api)
	s.resourceRoutes(api)
	s.scheduleRoutes(api)
	s.avatarGenRoutes(api)
	s.browserRoutes(api)
	s.ouraRoutes(api)
	s.groupChatRoutes(api)
	api.HandleFunc("POST /api/bots/{bot}/chats/import", s.importChat)
	api.HandleFunc("POST /api/devices/pair", s.device)
	api.HandleFunc("GET /api/devices/openrouter-key", s.device)
	api.HandleFunc("DELETE /api/devices/current", s.device)
	api.HandleFunc("GET /api/info", s.info)
	api.HandleFunc("GET /api/events", s.events)
	api.HandleFunc("POST /api/logout", func(w http.ResponseWriter, _ *http.Request) {
		s.Auth.Logout(w)
		writeJSON(w, map[string]bool{"ok": true})
	})

	root := http.NewServeMux()
	root.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "ok\n") })
	root.HandleFunc("POST /api/login", s.login)
	s.Auth.TrustedProxy = s.fromIngress
	s.shareRate = auth.NewRate(shareRequests, time.Second)
	s.shareRate.TrustedProxy = s.fromIngress
	s.shareRoutes(api, root)
	root.Handle("/api/", s.Auth.Require(s.publishing(api)))
	root.Handle("/js/", http.StripPrefix("/js/", static(s.Scripts)))
	root.Handle("/", static(s.Web))
	return secure(root)
}

// secure sets the headers every response gets. The policy allows only
// this origin's own scripts and styles: a chat message or an agent file
// that carries markup has nothing it could load or run.
func secure(next http.Handler) http.Handler {
	const csp = "default-src 'self'; img-src 'self' data: blob:; style-src 'self' 'unsafe-inline'; " +
		"connect-src 'self'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'self'"
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Content-Security-Policy", csp)
		next.ServeHTTP(w, r)
	})
}

func static(fsys fs.FS) http.Handler {
	files := http.FileServerFS(fsys)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The UI is rebuilt with every release; a stale cached script
		// against a new API is worse than a revalidation.
		w.Header().Set("Cache-Control", "no-cache")
		files.ServeHTTP(w, r)
	})
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Token string `json:"token"`
	}
	if !auth.OriginOK(r) {
		fail(w, http.StatusForbidden, errors.New("Login refused."))
		return
	}
	if !readJSON(w, r, &body) {
		return // readJSON has answered
	}
	if !s.Auth.Login(w, r, body.Token) {
		fail(w, http.StatusUnauthorized, errors.New("Wrong password, or too many wrong tries: wait a minute."))
		return
	}
	writeJSON(w, map[string]bool{"ok": true})
}

func (s *Server) syncInfo(answer map[string]any) {
	answer["sync_peer"] = s.Passive
	count := 0
	if s.Journal != nil && (s.Sync != nil || s.Passive) {
		var err error
		count, err = replica.ConflictCount(s.Journal, s.Passive)
		if err != nil {
			// A zero would clear the client's last conflict warning.
			log.Printf("api: counting sync conflicts: %v", err)
			return
		}
	}
	answer["sync_conflicts"] = count
}

// info tells a client what it talks to and whether the server can
// work: without a provider key no bot answers, and until ready there is
// no bot to talk to. Usage, limits and the reset time draw the budget
// meter.
func (s *Server) info(w http.ResponseWriter, r *http.Request) {
	now := time.Now().UTC()
	images := llmproxy.ImageInfo{Limit: s.Limits.Images}
	if s.Pictures != nil {
		images = s.Pictures.Images()
	}
	zone := "UTC"
	if s.Schedules != nil {
		zone = s.Schedules.Location().String()
	}
	answer := map[string]any{
		"device_pairing": s.Config != "" && s.deviceTLS(r), "chat_import": s.Config != "",
		"name": "assistants", "api": version.API, "version": version.Version,
		"usage": s.Usage(),
		"limits": map[string]any{"requests": s.Limits.Requests, "tokens": s.Limits.Tokens, "cost_usd": s.Limits.CostUSD,
			"images": s.Limits.Images},
		// Picture generation: whether the server has it, and how much
		// of the day's pictures is used.
		"images": images,
		// The zone the clock times of schedules are in.
		"timezone":  zone,
		"resets_at": time.Date(now.Year(), now.Month(), now.Day()+1, 0, 0, 0, 0, time.UTC),
		"providers": s.Providers,
		"ready":     s.Ready == nil || s.Ready(),
		"shares":    s.Shares != nil,
		// Whether a temporary chat can be made right now.
		"temporary": s.Chats.TempOff() == "",
	}
	s.syncInfo(answer)
	s.browserInfo(answer)
	s.ouraInfo(answer)
	answer["group_chat"] = s.GroupChat != nil
	answer["events"] = true // GET /api/events, since 0.12.0
	// HTML export was added after the API level that introduced Markdown.
	answer["html_export"] = true
	answer["branch_tree"] = true // GET …/tree
	if s.BotUsers != nil {
		// Whether every bot runs under a Linux user of its own, as the
		// runner says; left out while the runner has not answered.
		// false is a pod with ASSISTANTS_BOT_USERS=off: the bots can
		// read each other's files there.
		if on, known := s.BotUsers(); known {
			answer["bot_users"] = on
		}
	}
	if reason := s.Chats.TempOff(); reason != "" {
		// Why not, in the sentence a create would be refused with: a
		// client shows it on its disabled entry without asking.
		answer["temporary_reason"] = reason
	}
	writeJSON(w, answer)
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	writeJSONBody(w, v)
}

// writeJSONBody is for an answer whose status was written already.
func writeJSONBody(w http.ResponseWriter, v any) { _ = json.NewEncoder(w).Encode(v) }

// created201 answers 201 with the new thing. The content type is set
// before the status: headers written after WriteHeader are lost, and
// the answer would go out as text/plain.
func created201(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(v)
}

// fail answers with an error: {"error": text for a person, "code": a
// stable word for a program}. Not-found errors of the stores map to
// 404, a busy chat to 409, what is too large to 413; the status given
// is for everything else.
func fail(w http.ResponseWriter, status int, err error) {
	switch errorCode(err, "") {
	case "not_found", temporaryEnded:
		status = http.StatusNotFound
	case "busy":
		status = http.StatusConflict
	case "too_large":
		status = http.StatusRequestEntityTooLarge
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": userMessage(err), "code": errorCode(err, statusCode(status))})
}

// errorCode names an error for clients, which word their own messages
// for the cases they know: not_found, busy, stopped, spawn_failed.
func errorCode(err error, fallback string) string {
	switch {
	case errors.Is(err, chats.ErrTempEnded):
		// Before not_found, which it also is: a client that comes back
		// to the id shows the end, not "this chat no longer exists".
		return temporaryEnded
	case errors.Is(err, bots.ErrNotFound), errors.Is(err, sessions.ErrNotFound), errors.Is(err, fs.ErrNotExist):
		return "not_found"
	case chats.ErrBusy(err):
		return "busy"
	case chats.ErrStopped(err):
		return "stopped"
	case errors.Is(err, runner.ErrUnreachable):
		return "spawn_failed"
	case errors.Is(err, uploads.ErrTooLarge), errors.Is(err, shares.ErrTooLarge), errors.Is(err, uploads.ErrScratchFull):
		return "too_large"
	}
	return fallback
}

func statusCode(status int) string {
	switch status {
	case http.StatusBadRequest:
		return "bad_request"
	case http.StatusUnauthorized, http.StatusForbidden:
		return "auth"
	case http.StatusRequestEntityTooLarge:
		return "too_large"
	case http.StatusConflict:
		return "conflict"
	case http.StatusUnsupportedMediaType:
		return "not_image" // the one thing that is refused for its type: files?inline=image
	}
	return "failed"
}

// userMessage words an error for a person. Go's "package: " prefixes
// are for logs.
func userMessage(err error) string {
	switch errorCode(err, "") {
	case temporaryEnded:
		return temporaryEndedText
	case "not_found":
		if errors.Is(err, errNoTempChat) {
			return temporaryEndedText
		}
		return "Not found. It may have been deleted."
	case "spawn_failed":
		return "The assistant could not be started. Try again in a moment."
	}
	msg := err.Error()
	for _, prefix := range []string{"sessions: ", "bots: ", "pirpc: ", "runner: ", "uploads: ", "pi: "} {
		msg = strings.TrimPrefix(msg, prefix)
	}
	if msg == "connection closed" {
		msg = "The assistant stopped before it answered."
	}
	return msg
}

// readJSON decodes a small JSON body; on failure it has answered.
func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	if err := dec.Decode(v); err != nil {
		fail(w, http.StatusBadRequest, errors.New("The JSON body could not be read."))
		return false
	}
	return true
}

// clean trims a name a user typed and bounds it.
func clean(s string, max int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > max {
		s = string(r[:max])
	}
	return s
}
