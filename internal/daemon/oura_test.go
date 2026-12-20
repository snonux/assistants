package daemon

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"git.buetow.org/assistants/internal/api"
	"git.buetow.org/assistants/internal/llmproxy"
	"git.buetow.org/assistants/internal/oura"
)

func TestOuraTool(t *testing.T) {
	rec := httptest.NewRecorder()
	testTools(false, true, 0, false, false, nil).ServeHTTP(rec, httptest.NewRequest("POST", "/tools/oura", nil))
	if rec.Code != 401 {
		t.Fatal(rec.Code)
	}
	dir := t.TempDir()
	c := oura.Open(dir)
	store, bot, writeProfile := testToolBot(t, dir)
	writeProfile(`{"model":"openrouter/model","skills":[]}`)
	manager, ticket := testChatTicket(t, dir, bot, store)
	srv := &api.Server{Bots: store, Oura: c, BotUsers: func() (bool, bool) { return false, true }}
	proxy := &llmproxy.Proxy{}
	newTools(srv, manager, proxy, "")
	read := func(body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/tools/oura", strings.NewReader(body))
		req.Header.Set(ticketHeader, ticket)
		proxy.ServeHTTP(rec, req)
		return rec
	}
	if rec := read(`{}`); rec.Code != http.StatusForbidden {
		t.Fatalf("Oura requires bot opt-in, got %d: %s", rec.Code, rec.Body)
	}
	writeProfile(`{"model":"openrouter/model","skills":["oura"]}`)
	day := time.Now().UTC().Format(time.DateOnly)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/sleep" {
			_, _ = fmt.Fprintf(w, `{"data":[{"day":%q,"average_hrv":55,"id":"private"}]}`, day)
			return
		}
		if r.URL.Path == "/workout" {
			http.Error(w, "private", http.StatusForbidden)
			return
		}
		_, _ = fmt.Fprintf(w, `{"data":[{"day":%q,"total_calories":2000}]}`, day)
	}))
	defer upstream.Close()
	c.APIBase = upstream.URL + "/"
	for _, tc := range []struct {
		body   string
		status int
	}{{"{}", 503}, {`{"days":15}`, 400}, {`{"days":2}`, 200}} {
		if tc.status == 200 {
			if err := os.WriteFile(filepath.Join(dir, "tokens.json"), []byte(`{"access_token":"private","refresh_token":"private","expires_at":4102444800}`), 0600); err != nil {
				t.Fatal(err)
			}
		}
		rec = read(tc.body)
		body := rec.Body.String()
		if rec.Code != tc.status || strings.Contains(body, "private") {
			t.Fatalf("%d: %s", rec.Code, body)
		}
		if tc.status == 200 && (!strings.Contains(body, "2000") || !strings.Contains(body, "403")) {
			t.Fatal(body)
		}
	}
	if rec := read(`{"health":true}`); rec.Code != 200 || !strings.Contains(rec.Body.String(), "average_hrv") || strings.Contains(rec.Body.String(), "private") {
		t.Fatalf("health summary: %d %s", rec.Code, rec.Body)
	}
	writeProfile(`{"model":"openrouter/model","skills":[]}`)
	if rec := read(`{}`); rec.Code != http.StatusForbidden {
		t.Fatalf("removing the skill must revoke access on the live ticket, got %d: %s", rec.Code, rec.Body)
	}
}
