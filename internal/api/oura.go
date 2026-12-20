package api

import (
	"errors"
	"net/http"

	"git.buetow.org/assistants/internal/oura"
)

// The owner's side of the Oura connection: putting the personal OAuth
// app's credentials on the server, the URL to consent at once, and the
// one-time code back. The bots' side is the tool route (package
// daemon); nothing on this API hands out a token or the client secret,
// and /api/oura answers with whether the connection is set up and no
// more.

func (s *Server) ouraRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/oura", s.getOura)
	mux.HandleFunc("PUT /api/oura", s.putOura)
	mux.HandleFunc("GET /api/oura/authorize-url", s.ouraAuthorizeURL)
	mux.HandleFunc("POST /api/oura/exchange", s.ouraExchange)
}

// ouraInfo is the part of /api/info about the Oura connection.
func (s *Server) ouraInfo(answer map[string]any) {
	answer["oura"] = s.Oura != nil && s.Oura.Configured()
	if s.Oura != nil {
		answer["oura_authorized"] = s.Oura.Authorized()
	}
}

var errNoOura = errors.New("this server is not connected to Oura")

func (s *Server) getOura(w http.ResponseWriter, _ *http.Request) {
	if s.Oura == nil {
		fail(w, http.StatusNotFound, errNoOura)
		return
	}
	writeJSON(w, map[string]any{"configured": s.Oura.Configured(), "authorized": s.Oura.Authorized()})
}

// putOura stores the OAuth app's credentials. The secret is written
// and never read back: the status answers with booleans only.
func (s *Server) putOura(w http.ResponseWriter, r *http.Request) {
	if s.Oura == nil {
		fail(w, http.StatusNotFound, errNoOura)
		return
	}
	var cfg oura.Config
	if !readJSON(w, r, &cfg) {
		return
	}
	if err := s.Oura.SetConfig(cfg); err != nil {
		fail(w, http.StatusBadRequest, errors.New("check the app configuration and server storage"))
		return
	}
	writeJSON(w, map[string]bool{"ok": true})
}

func (s *Server) ouraAuthorizeURL(w http.ResponseWriter, _ *http.Request) {
	if s.Oura == nil {
		fail(w, http.StatusNotFound, errNoOura)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	u, err := s.Oura.AuthorizeURL()
	if err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, map[string]string{"url": u})
}

// ouraExchange spends the one-time authorization code the owner copied
// from the browser's address bar. Codes are short-lived and
// single-use, so a failure says to authorize again.
func (s *Server) ouraExchange(w http.ResponseWriter, r *http.Request) {
	if s.Oura == nil {
		fail(w, http.StatusNotFound, errNoOura)
		return
	}
	var body struct{ Code, State string }
	if !readJSON(w, r, &body) {
		return
	}
	if body.Code == "" || body.State == "" {
		fail(w, http.StatusBadRequest, errors.New(`the body is {"code":"…","state":"…"}`))
		return
	}
	if err := s.Oura.Exchange(r.Context(), body.Code, body.State); err != nil {
		fail(w, http.StatusBadRequest, errors.New("authorization failed, open a fresh authorize URL and send the new code and state"))
		return
	}
	writeJSON(w, map[string]bool{"ok": true})
}
