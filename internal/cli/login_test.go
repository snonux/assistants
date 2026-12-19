package cli

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/snonux/assistants/internal/version"
)

// loginServer answers /healthz and /api/info like the real server
// behind a reverse proxy with basic auth.
func loginServer(t *testing.T, proxyUser, proxyPass, token string, api int) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if proxyUser != "" {
			if u, p, ok := r.BasicAuth(); !ok || u != proxyUser || p != proxyPass {
				w.Header().Set("WWW-Authenticate", `Basic realm="proxy"`)
				w.WriteHeader(401)
				return
			}
		}
		switch r.URL.Path {
		case "/healthz":
			fmt.Fprint(w, "ok")
		case "/api/info":
			if r.Header.Get("X-Assistants-Token") != token {
				w.WriteHeader(401)
				fmt.Fprint(w, `{"error":"authentication required","code":"auth"}`)
				return
			}
			fmt.Fprintf(w, `{"name":"assistants","api":%d,"version":"9.9.9","ready":true}`, api)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func doLogin(t *testing.T, answers string) (string, error) {
	t.Helper()
	var out bytes.Buffer
	err := runLogin(strings.NewReader(answers), &out)
	return out.String(), err
}

func TestLoginSavesOnSuccess(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	srv := loginServer(t, "paul", "pw", "secret-token", version.API) // a server of this client's level
	out, err := doLogin(t, srv.URL+"\npaul\npw\nsecret-token\n")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	for _, want := range []string{"1/3 server reachable", "2/3 password accepted", fmt.Sprintf("3/3 API level %d matches", version.API), "Saved to"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in\n%s", want, out)
		}
	}
	cfg, _ := readConfigFile()
	if cfg.URL != srv.URL || cfg.Token != "secret-token" || cfg.BasicUser != "paul" || cfg.BasicPass != "pw" {
		t.Errorf("saved %+v", cfg)
	}
	if strings.Contains(out, "secret-token") {
		t.Error("the token must never be echoed")
	}
}

func TestLoginDistinguishesProxyFromToken(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	srv := loginServer(t, "paul", "pw", "tok", 1)
	out, err := doLogin(t, srv.URL+"\npaul\nWRONG\ntok\n")
	if exitCode(err) != exitAuth {
		t.Errorf("a refused login exits %d", exitCode(err))
	}
	if err == nil || !strings.Contains(out, "reverse proxy rejected the user name or password") {
		t.Errorf("proxy: err %v\n%s", err, out)
	}
	out, err = doLogin(t, srv.URL+"\npaul\npw\nbad-token\n")
	if err == nil || !strings.Contains(out, "wrong password, or too many wrong tries") || strings.Contains(out, "reverse proxy rejected") {
		t.Errorf("token: err %v\n%s", err, out)
	}
	if _, statErr := os.Stat(configFile()); statErr == nil {
		t.Error("nothing may be saved after a failed check")
	}
}

func TestLoginUnreachableAndAPILevels(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	out, err := doLogin(t, "http://127.0.0.1:1\n\ntok\n")
	if exitCode(err) != exitUnreachable || !strings.Contains(out, "cannot reach") {
		t.Errorf("unreachable: %v\n%s", err, out)
	}
	newer := loginServer(t, "", "", "t", 7)
	out, err = doLogin(t, newer.URL+"\n\nt\n")
	if err != nil || !strings.Contains(out, "update assistants") {
		t.Errorf("newer server: %v\n%s", err, out)
	}
	if msg := compareAPI([]byte(`{"api":0}`)); !strings.Contains(msg, "did not report") {
		t.Errorf("no level: %s", msg)
	}
}

func TestLoginKeepsSavedValuesOnBlankAnswers(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	srv := loginServer(t, "", "", "tok", 1)
	_ = writeConfigFile(Config{URL: srv.URL, Token: "tok"})
	if out, err := doLogin(t, "\n\n\n"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	cfg, _ := readConfigFile()
	if cfg.Token != "tok" || cfg.URL != srv.URL {
		t.Errorf("%+v", cfg)
	}
}
