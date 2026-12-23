package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"git.buetow.org/assistants/internal/client"
)

type directTransport func(*http.Request) (*http.Response, error)

func (fn directTransport) RoundTrip(r *http.Request) (*http.Response, error) { return fn(r) }

func directEnv(t *testing.T) {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	for _, key := range []string{"ASSISTANTS_URL", "ASSISTANTS_TOKEN", "ASSISTANTS_PASSWORD", "OPENROUTER_API_KEY", "ASSISTANTS_BASIC_USER", "ASSISTANTS_BASIC_PASS"} {
		t.Setenv(key, "")
	}
}

func TestDirectIndependentOfServer(t *testing.T) {
	directEnv(t)
	if err := writeConfigFile(Config{URL: "https://server.invalid", TokenCmd: "exit 1", DirectModel: "custom/model", DirectKeyCmd: "printf fixture"}); err != nil {
		t.Fatal(err)
	}
	old := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = old })
	calls := 0
	http.DefaultTransport = directTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.String() != "https://openrouter.ai/api/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer fixture" || r.Header.Get("X-Assistants-Token") != "" {
			t.Fatal("unexpected destination or credentials")
		}
		var body struct {
			Model    string
			Messages []struct{ Content string }
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Model != "custom/model" || len(body.Messages) != 2 || body.Messages[1].Content != "question" {
			t.Fatal("unexpected prompt")
		}
		data := "data: {\"choices\":[{\"delta\":{\"content\":\"hi\\u001b[0m\"}}]}\n\ndata: [DONE]\n"
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(data))}, nil
	})
	var out, stderr bytes.Buffer
	if code := Main([]string{"ask", "--direct"}, strings.NewReader("question"), &out, &stderr); code != 0 || out.String() != "hi[0m\n" || calls != 1 {
		t.Fatalf("got %q code %d, %s", out.String(), code, stderr.String())
	}
	if code := Main([]string{"ask", "--direct", "-c", "last", "question"}, nil, &out, &stderr); code != exitUsage || calls != 1 {
		t.Fatal("server chat forwarded")
	}
}

func TestDirectCacheAndRetry(t *testing.T) {
	directEnv(t)
	var turns []client.Exchange
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/bots":
			fmt.Fprint(w, `{"bots":[{"id":"id","name":"Ada","persona":"fixture","skills":["not-cached"]}]}`)
		case "/api/bots/id/chats/import":
			var x client.Exchange
			if err := json.NewDecoder(r.Body).Decode(&x); err != nil {
				t.Error(err)
			}
			turns = append(turns, x)
			if len(turns) == 2 {
				w.WriteHeader(503)
				return
			}
			fmt.Fprintf(w, `{"chat":"new","revision":%q}`, x.ID)
		default:
			t.Error("unexpected request")
			w.WriteHeader(404)
		}
	}))
	defer server.Close()
	t.Setenv("OPENROUTER_API_KEY", "fixture")
	t.Setenv("ASSISTANTS_PASSWORD", "example")
	t.Setenv("ASSISTANTS_URL", server.URL)
	if err := refreshDirect(io.Discard); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(profilePath(server.URL))
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("profile permissions")
	}
	s, err := newDirect("ada", "openrouter/test/model")
	if err != nil || s.bot.Persona != "fixture" || len(s.bot.Skills) > 0 || s.model != "test/model" {
		t.Fatal("profile or model")
	}
	s.turns = []client.Exchange{{ID: "one"}, {ID: "two"}}
	if s.interruptibleSync("", io.Discard) == nil || s.interruptibleSync("", io.Discard) != nil || s.interruptibleSync("", io.Discard) != nil {
		t.Fatal("retry failed")
	}
	if len(turns) != 3 || turns[0].Chat != "" || turns[1].Chat != "new" || turns[1].Base != "one" || turns[2].ID != "two" {
		t.Fatalf("imports: %+v", turns)
	}
	t.Setenv("ASSISTANTS_URL", "https://elsewhere.invalid")
	if _, err := newDirect("Ada", ""); err == nil {
		t.Fatal("profile leaked to another server")
	}
	t.Setenv("ASSISTANTS_URL", server.URL)
	if err := runLogout(io.Discard); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(profilePath(server.URL)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("profile retained after logout")
	}
}
