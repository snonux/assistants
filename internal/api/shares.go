package api

import (
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/snonux/assistants/internal/bots"
	"github.com/snonux/assistants/internal/sessions"
	"github.com/snonux/assistants/internal/shares"
)

// Shares are the one part of this server that answers without the
// password: /s/{id}, its data and its pictures. Everything about them
// is narrow on purpose. The three routes are registered one by one
// next to the login (nothing under /api/ is opened), they serve only
// what a snapshot holds (package shares), never a file of the agent's
// home, and they are rate limited per source.

// shareInfo is a share as its owner sees it.
type shareInfo struct {
	ID       string     `json:"id"`
	Path     string     `json:"path"`
	URL      string     `json:"url,omitempty"`
	Title    string     `json:"title"`
	Created  time.Time  `json:"created"`
	Expires  *time.Time `json:"expires,omitempty"`
	Bot      string     `json:"bot"`
	BotName  string     `json:"bot_name"` // for a list over all bots
	BotRole  string     `json:"bot_role"` // the bot's role, "" without one
	Chat     string     `json:"chat"`
	Messages int        `json:"messages"` // how many
	Photos   bool       `json:"photos"`   // pictures were copied into it
}

func (s *Server) shareInfo(sh *shares.Share) shareInfo {
	info := shareInfo{ID: sh.ID, Path: "/s/" + sh.ID, Title: sh.Title, Created: sh.Created, Expires: sh.Expires,
		Bot: sh.Bot, BotName: sh.BotName, BotRole: sh.BotRole, Chat: sh.Chat, Messages: len(sh.Messages), Photos: sh.Photos > 0}
	// The bot's name and role as they are now; the snapshot's (which
	// the public page shows) for a bot that is gone.
	if b, err := s.Bots.Get(sh.Bot); err == nil {
		info.BotName, info.BotRole = b.Name, b.Role
	}
	if s.PublicURL != "" {
		info.URL = strings.TrimRight(s.PublicURL, "/") + info.Path
	}
	return info
}

func (s *Server) shareRoutes(api, root *http.ServeMux) {
	api.HandleFunc("POST /api/shares", s.sharesOn(s.createShare))
	api.HandleFunc("GET /api/shares", s.sharesOn(s.listShares))
	api.HandleFunc("DELETE /api/shares/{id}", s.sharesOn(s.deleteShare))
	root.HandleFunc("GET /s/{id}", s.public(s.sharePage))
	root.HandleFunc("GET /s/{id}/data.json", s.public(s.shareData))
	root.HandleFunc("GET /s/{id}/photo/{n}", s.public(s.sharePhoto))
}

// sharesOn refuses the owner's routes when shares are switched off.
func (s *Server) sharesOn(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.Shares == nil {
			failCode(w, http.StatusForbidden, "shares_off", "Sharing is switched off on this server.")
			return
		}
		next(w, r)
	}
}

// failCode answers an error with a code of its own.
func failCode(w http.ResponseWriter, status int, code, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": message, "code": code})
}

// maxExpiresDays bounds expires_days, so the date stays a date.
const maxExpiresDays = 3650

// shareable answers for a chat no share can be made of right now, and
// reports whether one can. A temporary chat is never shared: a share is
// a copy that is kept, and public.
func (s *Server) shareable(w http.ResponseWriter, botID, chatID string) bool {
	if s.refuseTemporary(w, botID, chatID, "A temporary chat cannot be shared: a share is a copy that is kept. Export it as Markdown to keep it yourself.") {
		return false
	}
	// Not while it answers: the snapshot would end in the middle.
	if _, running := s.Chats.Live(botID)[chatID]; running {
		failCode(w, http.StatusConflict, "busy", "The assistant is still answering in this chat.")
		return false
	}
	return true
}

func (s *Server) createShare(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Bot         string   `json:"bot"`
		Chat        string   `json:"chat"`
		Entries     []string `json:"entries"`
		Title       string   `json:"title"`
		ExpiresDays int      `json:"expires_days"`
		Photos      bool     `json:"photos"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	if body.ExpiresDays < 0 || body.ExpiresDays > maxExpiresDays {
		fail(w, http.StatusBadRequest, errors.New("expires_days is a number of days, 0 for a share that stays"))
		return
	}
	bot, err := s.Bots.Get(body.Bot)
	if err != nil {
		fail(w, http.StatusNotFound, err)
		return
	}
	if !s.shareable(w, bot.ID, body.Chat) {
		return
	}
	sess, err := s.Sessions.Read(bot.ID, body.Chat)
	if err != nil {
		fail(w, http.StatusInternalServerError, err)
		return
	}
	sh, photos, err := s.snapshot(sess, bot, body.Entries, body.Photos)
	if err != nil {
		fail(w, shareStatus(err), err)
		return
	}
	if sh.Title = clean(body.Title, 120); sh.Title == "" {
		sh.Title = clean(sess.Name, 120)
	}
	if body.ExpiresDays > 0 {
		until := time.Now().UTC().AddDate(0, 0, body.ExpiresDays)
		sh.Expires = &until
	}
	if err := s.Shares.Create(sh, photos); err != nil {
		fail(w, http.StatusInternalServerError, errors.New("the share could not be saved"))
		return
	}
	created201(w, s.shareInfo(sh))
}

func shareStatus(err error) int {
	switch {
	case errors.Is(err, shares.ErrTooLarge):
		return http.StatusRequestEntityTooLarge
	case errors.Is(err, shares.ErrEmpty):
		return http.StatusBadRequest
	}
	return http.StatusInternalServerError // not_found is mapped by fail
}

// snapshot builds the public copy of a chat, or of the entries named.
func (s *Server) snapshot(sess *sessions.Session, bot *bots.Bot, entries []string, photos bool) (*shares.Share, [][]byte, error) {
	if entries != nil {
		known := map[string]bool{}
		for _, e := range sess.Entries {
			known[e.ID] = true
		}
		for _, id := range entries {
			if !known[id] {
				return nil, nil, sessions.ErrNotFound
			}
		}
	}
	names := s.modelNames()
	opt := shares.Options{
		Entries:   entries,
		ModelName: func(msg []byte) string { return names.of(msg, bot.Name) },
		// Should the model have written them out: the ids are not for
		// the public, and the directory's path holds one.
		Redact: map[string]string{sess.ID: "…", bot.ID: "…"},
	}
	if photos {
		opt.Photo = func(id string) []byte {
			_, data, err := s.Uploads.Open(id)
			if err != nil {
				return nil
			}
			return data
		}
	}
	msgs, pics, err := shares.Build(sess, opt)
	if err != nil {
		return nil, nil, err
	}
	return &shares.Share{Bot: bot.ID, Chat: sess.ID, BotName: bot.Name, BotRole: bot.Role, Messages: msgs}, pics, nil
}

func (s *Server) listShares(w http.ResponseWriter, _ *http.Request) {
	out := []shareInfo{}
	for _, sh := range s.Shares.List() {
		out = append(out, s.shareInfo(sh))
	}
	writeJSON(w, map[string]any{"shares": out})
}

func (s *Server) deleteShare(w http.ResponseWriter, r *http.Request) {
	if err := s.Shares.Delete(r.PathValue("id")); err != nil {
		fail(w, http.StatusNotFound, fs.ErrNotExist)
		return
	}
	writeJSON(w, map[string]bool{"ok": true})
}

// sharePolicy is the page's content security policy: its own script
// and style, pictures, and its own data. Nothing from anywhere else,
// no inline script, no frame around it.
const sharePolicy = "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self' blob: data:; " +
	"connect-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'"

// public wraps the three routes that need no password: the headers
// they all carry, the rate limit, and the share itself, looked up
// before the handler runs. An unknown, revoked or expired id, and every
// id while shares are off, is the same 404.
func (s *Server) public(next func(http.ResponseWriter, *http.Request, *shares.Share)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Robots-Tag", "noindex, nofollow") // a link is for who got it, not for search engines
		h.Set("Referrer-Policy", "no-referrer")    // the link is the secret: it must not travel on
		h.Set("Cache-Control", "private, no-store")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Content-Security-Policy", sharePolicy)
		if s.shareRate != nil && !s.shareRate.Allow(r) {
			h.Set("Retry-After", "10")
			http.Error(w, "Too many requests. Try again in a moment.", http.StatusTooManyRequests)
			return
		}
		if s.Shares == nil {
			http.Error(w, "Not found.", http.StatusNotFound)
			return
		}
		sh, err := s.Shares.Get(r.PathValue("id"))
		if err != nil {
			http.Error(w, "Not found. This link may have expired or been taken back.", http.StatusNotFound)
			return
		}
		next(w, r, sh)
	}
}

// sharePage is the static shell; its script fetches data.json and
// draws the messages.
func (s *Server) sharePage(w http.ResponseWriter, _ *http.Request, _ *shares.Share) {
	page, err := fs.ReadFile(s.Web, "share.html")
	if err != nil {
		http.Error(w, "Not found.", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write(page)
}

// shareData is what the public sees of a share: the stored messages,
// and nothing that says which chat or bot they are from.
func (s *Server) shareData(w http.ResponseWriter, _ *http.Request, sh *shares.Share) {
	writeJSON(w, map[string]any{"title": sh.Title, "created": sh.Created, "bot_name": sh.BotName, "bot_role": sh.BotRole, "messages": sh.Messages})
}

func (s *Server) sharePhoto(w http.ResponseWriter, r *http.Request, sh *shares.Share) {
	n, err := strconv.Atoi(r.PathValue("n"))
	if err != nil {
		http.Error(w, "Not found.", http.StatusNotFound)
		return
	}
	data, kind, err := s.Shares.Photo(sh.ID, n)
	if err != nil {
		http.Error(w, "Not found.", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", kind)
	_, _ = w.Write(data)
}
