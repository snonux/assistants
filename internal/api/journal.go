package api

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"git.buetow.org/assistants/internal/journal"
	"git.buetow.org/assistants/internal/replica"
)

func (s *Server) journalRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/timeline", func(w http.ResponseWriter, r *http.Request) {
		if s.Journal == nil {
			fail(w, 404, errors.New("Timeline is disabled."))
			return
		}
		before, _ := strconv.ParseInt(r.URL.Query().Get("before"), 10, 64)
		rows, err := s.Journal.Recent(r.URL.Query().Get("chat"), before, 100)
		if err != nil {
			fail(w, 500, errors.New("Timeline unavailable."))
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, map[string]any{"events": rows, "origin": s.Journal.Origin, "dropped": s.Journal.Dropped()})
	})
}

func (s *Server) syncRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/sync", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		st := replica.Status{Role: "off"}
		if s.Journal != nil {
			st.Origin = s.Journal.Origin
		}
		if s.Passive {
			st.Role = "peer"
			count, err := replica.ConflictCount(s.Journal, true)
			if err != nil {
				fail(w, 503, replica.ErrOffline)
				return
			}
			st.ConflictCount = count
		}
		if s.Sync != nil {
			var err error
			if st, err = s.Sync.Status(); err != nil {
				fail(w, 503, replica.ErrOffline)
				return
			}
		}
		writeJSON(w, st)
	})
	mux.HandleFunc("POST /api/sync", s.syncAction)
	mux.HandleFunc("GET /api/sync/{conflict}", s.syncAction)
	mux.HandleFunc("POST /api/sync/{conflict}", s.syncAction)
}

func (s *Server) syncAction(w http.ResponseWriter, r *http.Request) {
	if s.Sync == nil || s.Ready != nil && !s.Ready() {
		fail(w, 409, errors.New("Use the ready coordinator."))
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	var out any = map[string]bool{"ok": true}
	var err error
	id := r.PathValue("conflict")
	switch {
	case id == "":
		err = s.Sync.Run(r.Context())
	case r.Method == "GET":
		out, err = s.Sync.Inspect(r.Context(), id)
	default:
		var choice replica.Resolution
		if !readJSON(w, r, &choice) {
			return
		}
		choice.ID = id
		err = s.Sync.Resolve(r.Context(), choice)
	}
	if err != nil {
		fail(w, 409, errors.New("Sync incomplete. Check status and refresh both versions."))
		return
	}
	writeJSON(w, out)
}

// Only route patterns selected by the server can become activity labels.
// Never persist raw request paths, query strings, response bodies or tokens.
func (s *Server) observeRequest(r *http.Request, start time.Time) {
	var kind string
	switch r.Pattern {
	case "PUT /api/settings":
		kind = "settings.update"
	case "PUT /api/skills/{name}", "DELETE /api/skills/{name}":
		kind = "skill.change"
	case "PUT /api/prompts/{name}", "DELETE /api/prompts/{name}":
		kind = "prompt.change"
	case "PUT /api/bots/{bot}/avatar":
		kind = "avatar.update"
	case "POST /api/vault", "PUT /api/vault/{id}", "DELETE /api/vault/{id}":
		kind = "vault.change"
	case "POST /api/bots":
		kind = "bot.create"
	case "PATCH /api/bots/{bot}":
		kind = "bot.update"
	case "DELETE /api/bots/{bot}":
		kind = "bot.remove"
	case "PUT /api/bots/{bot}/memory":
		kind = "memory.write"
	case "POST /api/group-chat":
		kind = "group.message"
	case "PATCH /api/group-chat/settings":
		kind = "group.settings"
	case "POST /api/bots/{bot}/schedules":
		kind = "schedule.create"
	case "PUT /api/bots/{bot}/schedules/{id}":
		kind = "schedule.update"
	case "DELETE /api/bots/{bot}/schedules/{id}":
		kind = "schedule.remove"
	default:
		return
	}
	e := journal.Event{Kind: kind, Duration: time.Since(start).Microseconds()}
	if bot := r.PathValue("bot"); uuidPattern.MatchString(bot) {
		e.Bot = bot
	}
	s.Journal.Record(e)
}
