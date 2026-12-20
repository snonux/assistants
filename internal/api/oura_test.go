package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"git.buetow.org/assistants/internal/oura"
)

// ouraEnv is newEnv with an Oura client whose endpoints are local.
func ouraEnv(t *testing.T, tokenHandler http.HandlerFunc, apiHandler http.HandlerFunc) (*env, *oura.Client) {
	t.Helper()
	e := newEnv(t)
	tok := httptest.NewServer(tokenHandler)
	t.Cleanup(tok.Close)
	api := httptest.NewServer(apiHandler)
	t.Cleanup(api.Close)
	c := oura.Open(filepath.Join(e.config, "oura"))
	c.TokenURL, c.APIBase = tok.URL, api.URL+"/"
	e.server.Oura = c
	return e, c
}

func okTokens(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"token_type": "bearer", "access_token": "access-1", "expires_in": 86400, "refresh_token": "refresh-1",
	})
}

func TestOuraRoutes(t *testing.T) {
	e, c := ouraEnv(t, okTokens, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"data":[],"next_token":null}`))
	})

	var status struct{ Configured, Authorized bool }
	if code := e.do("GET", "/api/oura", nil, &status); code != 200 || status.Configured || status.Authorized {
		t.Fatalf("before setup: %d %+v", code, status)
	}

	// An incomplete config is refused.
	var body struct{ Error string }
	if code := e.do("PUT", "/api/oura", map[string]string{"client_id": "cid"}, &body); code != 400 {
		t.Fatalf("incomplete config: %d %+v", code, body)
	}
	if code := e.do("PUT", "/api/oura", map[string]string{
		"client_id": "cid", "client_secret": "csecret", "redirect_uri": "http://localhost:8080/callback",
	}, &body); code != 200 {
		t.Fatalf("config: %d %+v", code, body)
	}
	// The config is on disk at 0600 and the status says configured.
	if fi, err := os.Stat(filepath.Join(e.config, "oura", "config.json")); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("config.json: %v %v", fi, err)
	}
	if code := e.do("GET", "/api/oura", nil, &status); code != 200 || !status.Configured || status.Authorized {
		t.Fatalf("after config: %d %+v", code, status)
	}

	// The authorize URL carries the app's id and the redirect URI.
	var au struct{ URL string }
	if code := e.do("GET", "/api/oura/authorize-url", nil, &au); code != 200 {
		t.Fatalf("authorize-url: %d", code)
	}
	q, err := url.ParseQuery(strings.SplitN(au.URL, "?", 2)[1])
	if err != nil || q.Get("client_id") != "cid" || q.Get("redirect_uri") != "http://localhost:8080/callback" {
		t.Fatalf("authorize url: %q %v", au.URL, err)
	}

	if q.Get("state") == "" {
		t.Fatal("missing state")
	}
	if code := e.do("POST", "/api/oura/exchange", map[string]string{"code": "once", "state": "wrong"}, &body); code != 400 || c.Authorized() {
		t.Fatal("accepted wrong state")
	}
	if code := e.do("POST", "/api/oura/exchange", map[string]string{"code": "once", "state": q.Get("state")}, &body); code != 200 {
		t.Fatalf("exchange: %d %+v", code, body)
	}
	if code := e.do("GET", "/api/oura", nil, &status); code != 200 || !status.Configured || !status.Authorized {
		t.Fatalf("after exchange: %d %+v", code, status)
	}
	// The tokens are kept at 0600, and no route hands one out.
	if fi, err := os.Stat(filepath.Join(e.config, "oura", "tokens.json")); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("tokens.json: %v %v", fi, err)
	}
	var listed map[string]any
	if code := e.do("GET", "/api/oura", nil, &listed); code != 200 {
		t.Fatalf("status: %d", code)
	}
	for key := range listed {
		if strings.Contains(key, "token") || strings.Contains(key, "secret") {
			t.Errorf("the status leaks %q", key)
		}
	}

	// /api/info says the server is connected.
	var info struct {
		Oura           *bool `json:"oura"`
		OuraAuthorized *bool `json:"oura_authorized"`
	}
	if code := e.do("GET", "/api/info", nil, &info); code != 200 || info.Oura == nil || !*info.Oura || info.OuraAuthorized == nil || !*info.OuraAuthorized {
		t.Fatalf("info: %d %+v", code, info)
	}
	if !c.Authorized() {
		t.Fatal("the client says it is not authorized")
	}
}

func TestOuraRoutesWithoutAConnection(t *testing.T) {
	e := newEnv(t)
	for _, path := range []string{"/api/oura", "/api/oura/authorize-url"} {
		if code := e.do("GET", path, nil, nil); code != 404 {
			t.Errorf("%s without oura: %d", path, code)
		}
	}
	var body struct{ Error string }
	if code := e.do("PUT", "/api/oura", map[string]string{"client_id": "x", "client_secret": "y", "redirect_uri": "z"}, &body); code != 404 {
		t.Errorf("put without oura: %d", code)
	}
	if code := e.do("POST", "/api/oura/exchange", map[string]string{"code": "x"}, &body); code != 404 {
		t.Errorf("exchange without oura: %d", code)
	}
	var info struct {
		Oura *bool `json:"oura"`
	}
	if code := e.do("GET", "/api/info", nil, &info); code != 200 || info.Oura == nil || *info.Oura {
		t.Errorf("info without oura: %d %+v", code, info)
	}
}
