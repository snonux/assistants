package api

import (
	"errors"
	"net/http"

	"git.buetow.org/assistants/internal/bots"
	"git.buetow.org/assistants/internal/browse"
	"git.buetow.org/assistants/internal/vault"
)

// The owner's side of the headless browser (API level 6): answering
// what the browser asks, and the vault of saved logins. The bots' side
// is not here: their tool reaches the browser through the server's
// loopback port (package browse), and nothing on this API hands out a
// stored password, to anybody.

func (s *Server) browserRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/confirmations", s.listAllConfirmations)
	mux.HandleFunc("GET /api/bots/{bot}/chats/{chat}/confirmations", s.listConfirmations)
	mux.HandleFunc("POST /api/bots/{bot}/chats/{chat}/confirmations/{id}", s.answerConfirmation)
	mux.HandleFunc("GET /api/vault", s.listVault)
	mux.HandleFunc("POST /api/vault", s.createVault)
	mux.HandleFunc("PUT /api/vault/{id}", s.putVault)
	mux.HandleFunc("DELETE /api/vault/{id}", s.deleteVault)
}

// browserInfo is the part of /api/info about the browser and the vault.
func (s *Server) browserInfo(answer map[string]any) {
	answer["browser"] = s.Browser != nil
	if s.Browser == nil && s.BrowserOff != "" {
		// Why not, for the disabled switch in a bot's settings.
		answer["browser_reason"] = s.BrowserOff
	}
	answer["vault"] = s.Vault != nil
}

var errNoBrowser = errors.New("This server has no browser.")

func (s *Server) listConfirmations(w http.ResponseWriter, r *http.Request) {
	list := []browse.Pending{}
	if s.Browser != nil {
		list = s.Browser.Confirms.List(r.PathValue("bot"), r.PathValue("chat"))
	}
	writeJSON(w, map[string]any{"confirmations": list})
}

// listAllConfirmations is the one-request form for the clients that
// watch every chat: the same questions as the per-chat route, each
// with its bot and chat. The per-chat shape is unchanged.
func (s *Server) listAllConfirmations(w http.ResponseWriter, _ *http.Request) {
	list := []browse.PendingAt{}
	if s.Browser != nil {
		list = s.Browser.Confirms.ListAll()
	}
	writeJSON(w, map[string]any{"confirmations": list})
}

// answerConfirmation takes the user's yes or no for something the
// browser asked in this chat. Anything but a plain "yes" or "no" is
// refused rather than read as one of them.
func (s *Server) answerConfirmation(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Answer string `json:"answer"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	if body.Answer != browse.AnswerYes && body.Answer != browse.AnswerNo {
		fail(w, http.StatusBadRequest, errors.New(`The answer is "yes" or "no".`))
		return
	}
	if s.Browser == nil {
		fail(w, http.StatusNotFound, errNoBrowser)
		return
	}
	err := s.Browser.Confirms.Answer(r.PathValue("bot"), r.PathValue("chat"), r.PathValue("id"), body.Answer == browse.AnswerYes)
	if err != nil {
		// Answered by another client, expired, or never there: the
		// client closes its dialog either way.
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		writeJSONBody(w, map[string]string{"error": "This question is not waiting any more: it was answered or has expired.", "code": "confirmation_gone"})
		return
	}
	writeJSON(w, map[string]bool{"ok": true})
}

// vaultStore answers 404 itself when the server has no vault.
func (s *Server) vaultStore(w http.ResponseWriter) *vault.Store {
	if s.Vault == nil {
		fail(w, http.StatusNotFound, errors.New("This server has no vault."))
	}
	return s.Vault
}

func failVault(w http.ResponseWriter, err error) {
	if errors.Is(err, vault.ErrNotFound) {
		fail(w, http.StatusNotFound, errors.New("Not found. It may have been deleted."))
		return
	}
	fail(w, http.StatusBadRequest, err)
}

// listVault lists the saved logins: everything but the passwords. No
// route returns one; a password is written here and never read back.
func (s *Server) listVault(w http.ResponseWriter, _ *http.Request) {
	if store := s.vaultStore(w); store != nil {
		writeJSON(w, map[string]any{"entries": store.List()})
	}
}

func (s *Server) createVault(w http.ResponseWriter, r *http.Request) {
	store := s.vaultStore(w)
	var change vault.Change
	if store == nil || !readJSON(w, r, &change) {
		return
	}
	entry, err := store.Create(change)
	if err != nil {
		failVault(w, err)
		return
	}
	created201(w, entry)
}

func (s *Server) putVault(w http.ResponseWriter, r *http.Request) {
	store := s.vaultStore(w)
	var change vault.Change
	if store == nil || !readJSON(w, r, &change) {
		return
	}
	entry, err := store.Update(r.PathValue("id"), change)
	if err != nil {
		failVault(w, err)
		return
	}
	writeJSON(w, entry)
}

// deleteVault removes a login and takes it off every bot that could
// use it: an id in a profile that names nothing would only confuse.
func (s *Server) deleteVault(w http.ResponseWriter, r *http.Request) {
	store := s.vaultStore(w)
	if store == nil {
		return
	}
	id := r.PathValue("id")
	if err := store.Delete(id); err != nil {
		failVault(w, err)
		return
	}
	s.dropVaultEntry(id)
	writeJSON(w, map[string]bool{"ok": true})
}

func (s *Server) dropVaultEntry(id string) {
	list, err := s.Bots.List()
	if err != nil {
		return
	}
	for _, b := range list {
		kept := make([]string, 0, len(b.Vault))
		for _, v := range b.Vault {
			if v != id {
				kept = append(kept, v)
			}
		}
		if len(kept) == len(b.Vault) {
			continue
		}
		if _, err := s.Bots.Update(b.ID, func(bot *bots.Bot) { bot.Vault = kept }); err == nil {
			s.Chats.Invalidate(b.ID) // its chats restart without the vault tool, if this was the last
		}
	}
}
