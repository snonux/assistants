package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"git.buetow.org/assistants/internal/client"
)

func TestOuraSkill(t *testing.T) {
	for _, test := range []struct{ action, before, after string }{
		{"enable", `["research"]`, `["research","oura"]`},
		{"disable", `["oura","research"]`, `["research"]`},
		{"disable", `["oura"]`, `[]`},
		{"enable", `["oura"]`, ""},
	} {
		a := newAdminServer(t)
		a.bots = `{"bots":[{"id":"b1","name":"Ada","skills":` + test.before + `}]}`
		if _, msg, code := cli(t, "", "oura", test.action, "Ada"); code != 0 {
			t.Fatal(msg)
		}
		want := ""
		if test.after != "" {
			want = `PATCH /api/bots/b1 {"skills":` + test.after + `}`
		}
		if got := a.called("PATCH"); got != want {
			t.Fatalf("got %q want %q", got, want)
		}
	}
	if _, _, code := cli(t, "", "oura", "enable", ""); code != exitUsage {
		t.Fatal("empty selector accepted")
	}
}

func TestOuraAmbiguousName(t *testing.T) {
	a := newAdminServer(t)
	a.bots = `{"bots":[{"id":"b1","name":"Ada"},{"id":"b2","name":"ada"}]}`
	if _, _, code := cli(t, "", "oura", "enable", "Ada"); code != exitUsage || a.called("PATCH") != "" {
		t.Fatal("granted access by ambiguous name")
	}
	if _, msg, code := cli(t, "", "oura", "enable", "b2"); code != 0 || a.called("PATCH /api/bots/b2") == "" {
		t.Fatal("unique ID failed", msg)
	}
}

func TestOuraCallback(t *testing.T) {
	codes := make(chan string, 1)
	handler := ouraHandler("expected", codes)
	for _, target := range []string{
		ouraCallback + "?state=wrong&code=x",
		"http://example.org/callback?state=expected&code=x",
		ouraCallback + "?state=expected",
		ouraCallback + "?state=expected&code=x&error=denied",
	} {
		rec := httptest.NewRecorder()
		handler(rec, httptest.NewRequest("GET", target, nil))
		if rec.Code != 400 || len(codes) != 0 {
			t.Fatal(target)
		}
	}
	rec := httptest.NewRecorder()
	handler(rec, httptest.NewRequest("GET", ouraCallback+"?state=expected&error=denied", nil))
	if len(codes) != 1 || <-codes != "" {
		t.Fatal("denial ignored")
	}
}

func TestOuraAuthorization(t *testing.T) {
	link := "https://cloud.ouraring.com/oauth/authorize?state=expected&redirect_uri=" + url.QueryEscape(ouraCallback)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/oura", func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprint(w, `{"configured":true,"authorized":false}`)
	})
	mux.HandleFunc("PUT /api/oura", func(w http.ResponseWriter, r *http.Request) {
		var cfg map[string]string
		if json.NewDecoder(r.Body).Decode(&cfg) != nil || cfg["client_id"] != "id" || cfg["client_secret"] != "secret" || cfg["redirect_uri"] != ouraCallback {
			t.Error("wrong config")
		}
	})
	mux.HandleFunc("GET /api/oura/authorize-url", func(w http.ResponseWriter, r *http.Request) { _, _ = fmt.Fprintf(w, `{"url":%q}`, link) })
	exchanged := make(chan bool, 1)
	mux.HandleFunc("POST /api/oura/exchange", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]string
		exchanged <- json.NewDecoder(r.Body).Decode(&body) == nil && body["code"] == "once" && body["state"] == "expected"
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	t.Setenv("ASSISTANTS_URL", srv.URL)
	t.Setenv("ASSISTANTS_PASSWORD", "pw")
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if out, msg, code := cli(t, "", "oura", "status"); code != 0 || !strings.Contains(out, "configured: true, authorization stored: false") {
		t.Fatal(out, msg)
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	done := make(chan error, 1)
	go func() { done <- authorizeOura(client.New(srv.URL, "pw"), ln, "id", "secret", io.Discard) }()
	req, err := http.NewRequest("GET", "http://"+ln.Addr().String()+"/callback?state=expected&code=once", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Host = "localhost:18733"
	resp, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	select {
	case err := <-done:
		if err != nil || resp.StatusCode != 200 || len(exchanged) != 1 || !<-exchanged {
			t.Fatal("exchange failed", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("callback timed out")
	}
}

func TestOuraReuseSavedApp(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Path != "/api/oura/authorize-url" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		_, _ = fmt.Fprint(w, `{"url":"https://example.org/invalid"}`)
	}))
	defer srv.Close()
	err := authorizeOura(client.New(srv.URL, "pw"), nil, "", "", io.Discard)
	if err == nil || err.Error() != "unexpected Oura consent URL" {
		t.Fatalf("expected invalid consent URL, got %v", err)
	}
}
