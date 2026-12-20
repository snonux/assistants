package browse

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestReconcileBotsRecoversAfterLostDeleteAndServerRestart(t *testing.T) {
	present := map[string]bool{"deleted": true, "retained": true, "uncertain": true}
	var mu sync.Mutex
	down, lost := true, true
	firstClose := make(chan struct{}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch {
		case down:
			if r.Method == http.MethodDelete {
				firstClose <- struct{}{}
			}
			w.WriteHeader(http.StatusServiceUnavailable)
		case r.Method == http.MethodGet && r.URL.Path == "/v1/status":
			var botList []map[string]string
			for id := range present {
				botList = append(botList, map[string]string{"bot": id})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"bots": botList})
		case r.Method == http.MethodDelete:
			if lost {
				w.WriteHeader(http.StatusBadGateway)
				return
			}
			delete(present, strings.TrimPrefix(r.URL.Path, "/v1/bots/"))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	exists := func(id string) (bool, error) {
		if id == "uncertain" {
			return false, errors.New("profile storage unavailable")
		}
		return id == "retained", nil
	}
	s := &Service{Daemon: NewClient(srv.URL, testToken), Confirms: NewConfirms()}
	s.CloseBot("deleted")
	select {
	case <-firstClose:
	case <-time.After(time.Second):
		t.Fatal("bot deletion did not notify the daemon")
	}
	if err := s.ReconcileBots(t.Context(), exists); err == nil || !strings.Contains(err.Error(), "HTTP 503") {
		t.Errorf("daemon outage: %v", err)
	}
	mu.Lock()
	down = false
	mu.Unlock()
	if err := s.ReconcileBots(t.Context(), exists); err == nil || !strings.Contains(err.Error(), "HTTP 502") {
		t.Errorf("lost daemon delete: %v", err)
	}
	mu.Lock()
	lost = false
	mu.Unlock()
	// A replacement server has none of the old server's browser sessions.
	s = &Service{Daemon: NewClient(srv.URL, testToken), Confirms: NewConfirms()}
	_ = s.ReconcileBots(t.Context(), exists)
	mu.Lock()
	defer mu.Unlock()
	if present["deleted"] || !present["retained"] || !present["uncertain"] {
		t.Errorf("daemon browsers after reconciliation: %v", present)
	}
}
