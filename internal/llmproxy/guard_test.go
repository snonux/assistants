package llmproxy

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const testModels = `{"providers":{
 "ollama-cloud":{"baseUrl":"http://127.0.0.1:8081/ollama/v1","models":[{"id":"gemma4:31b-cloud","cost":{"input":0,"output":0}}]},
 "openrouter":{"baseUrl":"http://127.0.0.1:8081/openrouter/v1","models":[{"id":"qwen/qwen4-35b-a3b","cost":{"input":1,"output":2}}]}}}`

// guarded is a proxy with a model list and its Host check, in front of
// a provider that answers with the given body.
func guarded(t *testing.T, limits Limits, answer string) (*Proxy, *int) {
	t.Helper()
	calls := 0
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls++
		_, _ = io.WriteString(w, answer)
	}))
	t.Cleanup(up.Close)
	models := filepath.Join(t.TempDir(), "models.json")
	if err := os.WriteFile(models, []byte(testModels), 0o644); err != nil {
		t.Fatal(err)
	}
	return New(Config{OpenRouterKey: "sk-or", OllamaKey: "sk-ol", OpenRouterURL: up.URL, OllamaURL: up.URL,
		Limits: limits, ModelsFile: models, Hosts: Hosts("127.0.0.1:8081")}), &calls
}

func post(p *Proxy, path, body string, headers ...string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("POST", "http://127.0.0.1:8081"+path, strings.NewReader(body))
	for i := 0; i+1 < len(headers); i += 2 {
		if headers[i] == "Host" {
			req.Host = headers[i+1]
			continue
		}
		req.Header.Set(headers[i], headers[i+1])
	}
	rec := httptest.NewRecorder()
	p.ServeHTTP(rec, req)
	return rec
}

// Only the models of models.json are forwarded, each to its own
// provider, and a body cannot name a second model past the check.
func TestOnlyListedModels(t *testing.T) {
	p, calls := guarded(t, Limits{}, `{"usage":{"total_tokens":3}}`)
	for _, ok := range []struct{ path, body string }{
		{"/ollama/v1/chat/completions", `{"model":"gemma4:31b-cloud","messages":[]}`},
		{"/openrouter/v1/chat/completions", `{"messages":[],"model":"qwen/qwen4-35b-a3b"}`},
		{"/openrouter/v1/chat/completions", `{"model":"qwen/qwen4-35b-a3b","models":["qwen/qwen4-35b-a3b"]}`},
		{"/ollama/api/web_search", `{"query":"x"}`}, // names no model: not a chat
	} {
		if rec := post(p, ok.path, ok.body); rec.Code != 200 {
			t.Errorf("%s %s: %d %s", ok.path, ok.body, rec.Code, rec.Body)
		}
	}
	before := *calls
	for _, bad := range []struct{ path, body string }{
		{"/openrouter/v1/chat/completions", `{"model":"openai/gpt-9-pro"}`},
		{"/openrouter/v1/chat/completions", `{"model":"gemma4:31b-cloud"}`}, // another provider's
		{"/ollama/v1/chat/completions", `{"model":"qwen/qwen4-35b-a3b"}`},
		{"/openrouter/v1/chat/completions", `{"messages":[]}`},
		{"/openrouter/v1/chat/completions", `{"model":["qwen/qwen4-35b-a3b"]}`},
		{"/openrouter/v1/chat/completions", `{"model":"qwen/qwen4-35b-a3b","models":["openai/gpt-9-pro"]}`},
		// Two parsers, two readings: none of these may pass as the listed model.
		{"/openrouter/v1/chat/completions", `{"model":"openai/gpt-9-pro","Model":"qwen/qwen4-35b-a3b"}`},
		{"/openrouter/v1/chat/completions", `{"model":"openai/gpt-9-pro","model":"qwen/qwen4-35b-a3b"}`},
		{"/openrouter/v1/chat/completions", `{"model":"qwen/qwen4-35b-a3b","model":"openai/gpt-9-pro"}`},
		{"/openrouter/v1/chat/completions", `{"model":"qwen/qwen4-35b-a3b"`},
		{"/openrouter/v1/chat/completions", `["qwen/qwen4-35b-a3b"]`},
		{"/openrouter/v1/chat/completions", ``},
	} {
		rec := post(p, bad.path, bad.body)
		if rec.Code != http.StatusForbidden {
			t.Errorf("%s %s: %d, want 403", bad.path, bad.body, rec.Code)
		}
	}
	if *calls != before {
		t.Error("a refused model reached the provider")
	}
	if u := p.Usage(); u.Requests != 4 {
		t.Errorf("refused requests were counted: %+v", u)
	}
}

// A models.json that cannot be read refuses every chat: the list is a
// wall, and a wall that is missing must not be an open door.
func TestUnreadableModelListRefuses(t *testing.T) {
	p := New(Config{OllamaKey: "k", OllamaURL: "http://127.0.0.1:1", ModelsFile: filepath.Join(t.TempDir(), "none.json")})
	if rec := post(p, "/ollama/v1/chat/completions", `{"model":"gemma4:31b-cloud"}`); rec.Code != http.StatusForbidden {
		t.Errorf("without a model list: %d", rec.Code)
	}
}

// A request a browser made for a web page is refused: it carries
// Origin or Sec-Fetch-Site, or a Host that is not the proxy's own. What
// node's fetch sends (Sec-Fetch-Mode, no Origin) passes.
func TestWebPagesAreRefused(t *testing.T) {
	p, calls := guarded(t, Limits{}, `{}`)
	const path, body = "/ollama/v1/chat/completions", `{"model":"gemma4:31b-cloud"}`
	for _, ok := range [][]string{
		{"Sec-Fetch-Mode", "cors", "Accept-Language", "*", "User-Agent", "node"},
		{"Host", "localhost:8081"},
	} {
		if rec := post(p, path, body, ok...); rec.Code != 200 {
			t.Errorf("%v: %d %s", ok, rec.Code, rec.Body)
		}
	}
	before := *calls
	for _, bad := range [][]string{
		{"Origin", "http://127.0.0.1:8081"}, // even its own: nothing legitimate sends one
		{"Origin", "null"},
		{"Sec-Fetch-Site", "cross-site"},
		{"Sec-Fetch-Site", "same-origin"},
		{"Host", "evil.example:8081"}, // DNS rebinding
		{"Host", "127.0.0.1:8080"},
		{"Host", "127.0.0.1"},
	} {
		if rec := post(p, path, body, bad...); rec.Code != http.StatusForbidden {
			t.Errorf("%v: %d, want 403", bad, rec.Code)
		}
	}
	if *calls != before {
		t.Error("a refused request reached the provider")
	}
}

// The cost a provider reports is counted, and the daily money cap stops
// the provider that bills, not the one that does not.
func TestCostIsCountedAndCapped(t *testing.T) {
	stream := "data: {\"choices\":[{\"delta\":{\"content\":\"the \\\"cost\\\": 99 is a lie\"}}]}\n\n" +
		"data: {\"usage\":{\"prompt_tokens\":24,\"total_tokens\":44,\"cost\":0.25,\"cost_details\":{\"upstream_inference_cost\":7}}}\n\ndata: [DONE]\n\n"
	p, _ := guarded(t, Limits{CostUSD: 0.5}, stream)
	const paid, free = "/openrouter/v1/chat/completions", "/ollama/v1/chat/completions"
	const paidBody, freeBody = `{"model":"qwen/qwen4-35b-a3b"}`, `{"model":"gemma4:31b-cloud"}`
	for i := 0; i < 2; i++ {
		if rec := post(p, paid, paidBody); rec.Code != 200 {
			t.Fatalf("request %d: %d", i, rec.Code)
		}
	}
	if u := p.Usage(); u.CostUSD != 0.5 || u.Tokens != 88 {
		t.Errorf("usage: %+v", u)
	}
	rec := post(p, paid, paidBody)
	if rec.Code != http.StatusTooManyRequests || !strings.Contains(rec.Body.String(), "spending limit") {
		t.Errorf("over the money cap: %d %s", rec.Code, rec.Body)
	}
	if rec := post(p, free, freeBody); rec.Code != 200 {
		t.Errorf("the provider that does not bill was stopped too: %d", rec.Code)
	}
}

// An answer of a priced model that names no cost is charged by the
// listed price: leaving the usage out of a request is no way past the
// cap. A free model costs nothing either way.
func TestCostIsEstimatedWhenNotReported(t *testing.T) {
	p, _ := guarded(t, Limits{}, `data: {"choices":[]}`+"\n\n")
	post(p, "/ollama/v1/chat/completions", `{"model":"gemma4:31b-cloud"}`)
	if u := p.Usage(); u.CostUSD != 0 {
		t.Errorf("a free model cost %v", u.CostUSD)
	}
	post(p, "/openrouter/v1/chat/completions", `{"model":"qwen/qwen4-35b-a3b","messages":"`+strings.Repeat("x", 4000)+`"}`)
	// About 1000 tokens in at 1 USD and at least 500 out at 2 USD per million.
	if u := p.Usage(); u.CostUSD < 0.0019 || u.CostUSD > 0.0021 {
		t.Errorf("estimated cost: %v", u.CostUSD)
	}
}

func TestHosts(t *testing.T) {
	if got := strings.Join(Hosts("127.0.0.1:8081"), " "); got != "127.0.0.1:8081 localhost:8081" {
		t.Errorf("loopback: %q", got)
	}
	if got := strings.Join(Hosts(":9000"), " "); got != "127.0.0.1:9000 localhost:9000" {
		t.Errorf("any address: %q", got)
	}
	if got := strings.Join(Hosts("10.1.2.3:9000"), " "); !strings.HasSuffix(got, " 10.1.2.3:9000") {
		t.Errorf("a named address: %q", got)
	}
}
