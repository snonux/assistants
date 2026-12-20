package daemon

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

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
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/workout" {
			http.Error(w, "private", http.StatusForbidden)
			return
		}
		_, _ = w.Write([]byte(`{"data":[{"day":"2026-12-19","total_calories":2000}]}`))
	}))
	defer api.Close()
	c.APIBase = api.URL + "/"
	for _, tc := range []struct {
		body   string
		status int
	}{{"{}", 503}, {`{"days":15}`, 400}, {"{}", 200}} {
		if tc.status == 200 {
			if err := os.WriteFile(filepath.Join(dir, "tokens.json"), []byte(`{"access_token":"private","refresh_token":"private","expires_at":4102444800}`), 0600); err != nil {
				t.Fatal(err)
			}
		}
		rec = httptest.NewRecorder()
		serveOura(rec, httptest.NewRequest("POST", "/tools/oura", strings.NewReader(tc.body)), c, time.Date(2026, 12, 19, 0, 0, 0, 0, time.UTC))
		body := rec.Body.String()
		if rec.Code != tc.status || strings.Contains(body, "private") {
			t.Fatalf("%d: %s", rec.Code, body)
		}
		if tc.status == 200 && (!strings.Contains(body, "2000") || !strings.Contains(body, "403")) {
			t.Fatal(body)
		}
	}
}
