package browser

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Handler is the daemon's HTTP API: docs/browserd.md. Everything but
// /healthz needs the bearer token.
func (p *Pool) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	})
	mux.Handle("GET /v1/status", p.auth(p.handleStatus))
	const chat = "/v1/bots/{bot}/chats/{chat}"
	mux.Handle("POST "+chat+"/act", p.auth(p.handleAct))
	mux.Handle("POST "+chat+"/confirm", p.auth(p.handleConfirm))
	mux.Handle("GET "+chat+"/downloads/{handle}", p.auth(p.handleDownload))
	mux.Handle("PUT "+chat+"/uploads", p.auth(p.handleUpload))
	mux.Handle("DELETE "+chat, p.auth(p.handleDelete))
	mux.Handle("DELETE /v1/bots/{bot}", p.auth(p.handleDeleteBot))
	return mux
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}

// tokenOK compares in constant time. Both sides are hashed first, so
// that neither the token's length nor a matching prefix shows in the
// time the comparison takes.
func tokenOK(got, want string) bool {
	g, w := sha256.Sum256([]byte(got)), sha256.Sum256([]byte(want))
	return want != "" && subtle.ConstantTimeCompare(g[:], w[:]) == 1
}

// auth lets a request through with the bearer token and well-formed
// bot and chat ids. The answer to a wrong token says nothing about it.
func (p *Pool) auth(next http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok || !tokenOK(got, p.cfg.Token) {
			writeErr(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		bot, chat := r.PathValue("bot"), r.PathValue("chat")
		if (bot != "" && !botIDRe.MatchString(bot)) || (chat != "" && !chatIDRe.MatchString(chat)) {
			writeErr(w, http.StatusBadRequest, "the bot and chat ids may hold letters, digits, dot, dash and underscore only")
			return
		}
		next(w, r)
	})
}

func (p *Pool) handleAct(w http.ResponseWriter, r *http.Request) {
	var req Request
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		// A model's malformed arguments are the caller's to catch; this
		// is a broken call of the API.
		writeErr(w, http.StatusBadRequest, "the body must be a JSON object with an action")
		return
	}
	t0 := time.Now()
	res := p.Act(r.PathValue("bot"), r.PathValue("chat"), req)
	// The log names the verb and its outcome, never its arguments:
	// they hold addresses, typed text and secrets. What a log that is
	// followed can tell from it: why a call failed (a reason of the
	// daemon's own, never the text, which may hold an address), what the
	// call brought back, and that it stopped at a question.
	p.log.Printf("browserd: act bot=%s chat=%s action=%q state=%s%s %dms", r.PathValue("bot"), r.PathValue("chat"), clipAction(req.Action), res.State, actExtras(res), time.Since(t0).Milliseconds())
	writeJSON(w, http.StatusOK, res)
}

// actExtras is what else the log of a call says: counts and the
// reason of a failure, nothing of the arguments.
func actExtras(res Result) string {
	var b strings.Builder
	if res.Reason != "" {
		fmt.Fprintf(&b, " reason=%s", res.Reason)
	}
	if n := len(res.Downloads); n > 0 {
		fmt.Fprintf(&b, " downloads=%d", n)
	}
	if res.Screenshot != nil {
		b.WriteString(" screenshot")
	}
	if res.Confirmation != nil {
		fmt.Fprintf(&b, " held=%d", len(res.Confirmation.Requests))
	}
	return b.String()
}

// clipAction keeps a made-up action name from flooding the log.
func clipAction(a string) string {
	if len(a) > 20 {
		return a[:20]
	}
	return a
}

func (p *Pool) handleConfirm(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Token  string `json:"token"`
		Answer string `json:"answer"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req); err != nil ||
		req.Token == "" || (req.Answer != "yes" && req.Answer != "no") {
		writeErr(w, http.StatusBadRequest, `the body must be {"token": "...", "answer": "yes" or "no"}`)
		return
	}
	res := p.Confirm(r.PathValue("bot"), r.PathValue("chat"), req.Token, req.Answer == "yes")
	p.log.Printf("browserd: confirm bot=%s chat=%s answer=%s state=%s", r.PathValue("bot"), r.PathValue("chat"), req.Answer, res.State)
	writeJSON(w, http.StatusOK, res)
}

func (p *Pool) handleDownload(w http.ResponseWriter, r *http.Request) {
	d, f, err := p.Download(r.PathValue("bot"), r.PathValue("chat"), r.PathValue("handle"))
	if err != nil {
		writeErr(w, http.StatusNotFound, "no such download")
		return
	}
	defer f.Close()
	h := w.Header()
	// Always opaque bytes: nothing that receives this may render it.
	h.Set("Content-Type", "application/octet-stream")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Length", strconv.FormatInt(d.Size, 10))
	h.Set("X-Download-Name", url.PathEscape(d.Name))
	h.Set("X-Download-Raw-Name-Untrusted", url.PathEscape(d.RawName))
	io.Copy(w, f)
}

func (p *Pool) handleUpload(w http.ResponseWriter, r *http.Request) {
	name := r.URL.Query().Get("name")
	if name == "" {
		writeErr(w, http.StatusBadRequest, "the file's name is missing: PUT .../uploads?name=report.pdf")
		return
	}
	u, err := p.Upload(r.PathValue("bot"), r.PathValue("chat"), name, http.MaxBytesReader(w, r.Body, p.cfg.MaxUpload+1))
	var tooBig *http.MaxBytesError
	switch {
	case errors.Is(err, ErrTooLarge) || errors.As(err, &tooBig):
		writeErr(w, http.StatusRequestEntityTooLarge, "the file is larger than "+strconv.FormatInt(p.cfg.MaxUpload>>20, 10)+" MB")
	case errors.Is(err, errBusy) || errors.Is(err, errBusyBots):
		writeErr(w, http.StatusServiceUnavailable, err.Error())
	case err != nil:
		p.log.Printf("browserd: upload bot=%s chat=%s failed", r.PathValue("bot"), r.PathValue("chat"))
		writeErr(w, http.StatusInternalServerError, "the file could not be stored")
	default:
		writeJSON(w, http.StatusOK, u)
	}
}

func (p *Pool) handleDelete(w http.ResponseWriter, r *http.Request) {
	closed := p.CloseChat(r.PathValue("bot"), r.PathValue("chat"))
	writeJSON(w, http.StatusOK, map[string]any{"closed": closed})
}

// handleDeleteBot stops the browser of a bot that was deleted.
func (p *Pool) handleDeleteBot(w http.ResponseWriter, r *http.Request) {
	stopped := p.DeleteBot(r.PathValue("bot"))
	writeJSON(w, http.StatusOK, map[string]any{"stopped": stopped})
}

func (p *Pool) handleStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, p.Status())
}

// Run is the daemon: configuration from the environment, the API on
// the configured port, a clean stop on SIGTERM. It lives here, not in
// cmd/assistants-browserd, so that main.go stays a few lines.
// statusEvery is how often the daemon says what it holds: a log that is
// followed shows a living daemon between two calls, and one that stopped
// taking calls (or filling up) shows it before anybody asks.
const statusEvery = 5 * time.Minute

func (p *Pool) logStatus() {
	t := time.NewTicker(statusEvery)
	defer t.Stop()
	for range t.C {
		s := p.Status()
		p.log.Printf("browserd: status browsers=%d of %d contexts=%d pages=%d of %d memory=%dMiB of %dMiB",
			s.Browsers, s.MaxBrowsers, s.Contexts, s.Pages, s.MaxPages, s.MemoryBytes>>20, s.MemoryLimitBytes>>20)
	}
}

func Run() error {
	// No time stamps: the container runtime adds its own, as for the
	// other two daemons.
	logger := log.New(os.Stderr, "", 0)
	cfg, err := FromEnv()
	if err != nil {
		return err
	}
	if cfg.uid == 0 {
		return errors.New("browserd needs the browser pod's process and ownership capabilities")
	}
	p, err := NewPool(cfg, logger)
	if err != nil {
		return err
	}
	defer p.Close()
	srv := &http.Server{Addr: cfg.Listen, Handler: p.Handler(), ReadHeaderTimeout: 10 * time.Second}
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	errc := make(chan error, 1)
	go func() { errc <- srv.ListenAndServe() }()
	go p.logStatus()
	logger.Printf("browserd: listening on %s, browser %s (one per bot, started on first use; at most %d, %d pages)", cfg.Listen, cfg.Bin, cfg.MaxBrowsers, cfg.MaxPages)
	select {
	case err := <-errc:
		return err
	case <-stop:
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return srv.Shutdown(ctx)
}
