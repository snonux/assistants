package api

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gorilla/websocket"

	"git.buetow.org/assistants/internal/changes"
	"git.buetow.org/assistants/internal/replica"
)

// changesEvery is the least time between two notices to one client. A
// person sees no difference, and a run that starts, names its chat and
// ends within a moment makes every client load its lists once.
const changesEvery = 300 * time.Millisecond

// events is the stream of what to load again, one for all of a client's
// screen: see package changes and docs/API.md, "Changes".
func (s *Server) events(w http.ResponseWriter, r *http.Request) {
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer conn.Close()
	conn.SetReadLimit(4 << 10) // a client has nothing to say here
	sub := s.Changes.Subscribe()
	defer sub.Close()
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				return
			}
		}
	}()
	// Said once it listens: what a client loads after this is never older
	// than the first change it could have missed.
	if wsWrite(conn, map[string]string{"type": "listening"}) == nil {
		pumpChanges(conn, sub, done)
	}
}

func pumpChanges(conn *websocket.Conn, sub *changes.Sub, done <-chan struct{}) {
	ping := time.NewTicker(25 * time.Second) // as on a chat's stream, see pump
	defer ping.Stop()
	for {
		var err error
		select {
		case <-sub.Ready:
			select {
			case <-time.After(changesEvery):
			case <-done:
				return
			}
			if list := sub.Take(); len(list) > 0 {
				err = wsWrite(conn, map[string]any{"type": "changed", "changes": list})
			}
		case <-ping.C:
			if err = conn.WriteControl(websocket.PingMessage, nil, time.Now().Add(5*time.Second)); err == nil {
				err = wsWrite(conn, map[string]string{"type": "ping"})
			}
		case <-done:
			return
		}
		if err != nil {
			return
		}
	}
}

// publishing tells the clients of every request that changed something
// about a bot or its chats. It stands in front of the routes so that a
// new one cannot forget it; what runs in a chat by itself is reported by
// the chats (chats.Manager.OnChange).
func (s *Server) publishing(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.Journal != nil && (s.Sync != nil || s.Passive) && r.Header.Get("X-Assistants-Sync-Notice") == "1" {
			if count, err := replica.ConflictCount(s.Journal, s.Passive); err == nil {
				w.Header().Set("X-Assistants-Sync-Conflicts", strconv.Itoa(count))
			}
		}
		if s.Journal != nil && r.Method != "GET" {
			defer s.observeRequest(r, time.Now())
		}
		rest, ok := strings.CutPrefix(r.URL.Path, "/api/bots")
		if !ok || r.Method == http.MethodGet || r.Method == http.MethodHead {
			next.ServeHTTP(w, r) // also a stream, which needs the writer as it is
			return
		}
		rec := &statusWriter{ResponseWriter: w}
		next.ServeHTTP(rec, r)
		if rec.status >= 400 {
			return
		}
		if bot, deeper, _ := strings.Cut(strings.TrimPrefix(rest, "/"), "/"); deeper != "" {
			s.Changes.Chats(bot)
		} else {
			s.Changes.Bots()
		}
	})
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(status int) {
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}
