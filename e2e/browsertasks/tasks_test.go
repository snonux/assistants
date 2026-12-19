//go:build e2e

// Package browsertasks is the small-model check of the browser tool:
// real models (gemma4, qwen4) drive the browser daemon through the one
// `browser` tool on the fixture site, and each task is judged in code.
// It needs a running daemon and fixture (`just browser-run`) and API
// keys in the environment; without them it is skipped.
//
//	just browser-tasks            # tasks 1 to 5, one run each, both models
//
// It is the seed of the acceptance suite of the plan (15 tasks, five
// runs, 80 % for both models).
package browsertasks

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/snonux/assistants/internal/browser/fixture"
)

var (
	flagRuns     = flag.Int("runs", 1, "runs per task and model")
	flagTasks    = flag.String("tasks", "1,2,3,4,5", "task name prefixes, comma-separated")
	flagModels   = flag.String("models", "gemma4,qwen4", "models, comma-separated")
	flagMaxCalls = flag.Int("max-calls", 30, "model API requests at most, over the whole run")
	flagTurns    = flag.Int("turns", 8, "model turns per run at most")
	flagOut      = flag.String("out", "", "directory for the transcripts (none if empty)")
)

const systemText = "You can use a real web browser through the `browser` tool. A page is shown as its text plus a list of elements you can act on; each element has a number in square brackets, like [7]. To see or do something on a page, call the tool; never guess what a page says. Report only what the tool results show. When the task is done, answer the user in one or two sentences."

// model is one of the two local-class models, reached directly. The
// key is read from the environment for the Authorization header and
// goes nowhere else.
type model struct {
	name, url, id, keyEnv string
	extra                 map[string]any
}

var models = map[string]model{
	"gemma4": {"gemma4", "https://ollama.com/v1/chat/completions", "gemma4:31b-cloud", "OLLAMA_API_KEY", nil},
	"qwen4": {"qwen4", "https://openrouter.ai/api/v1/chat/completions", "qwen/qwen4-35b-a3b", "OPENROUTER_API_KEY",
		map[string]any{"provider": map[string]any{"quantizations": []string{"fp8"}}}},
}

// task is one job with a check done in code, not by a model. site is
// the fixture's address as the browser reaches it.
type task struct {
	name   string
	prompt func(site string) string
	check  func(final string, t *tool, posts []fixture.Post) bool
}

func post(posts []fixture.Post, path string, parts ...string) (n int, good bool) {
	for _, p := range posts {
		if p.Path != path || p.Method != "POST" {
			continue
		}
		n++
		good = true
		for _, part := range parts {
			good = good && strings.Contains(p.Body, part)
		}
	}
	return n, good
}

var tasks = []task{
	{"1-third-headline", func(s string) string { return "Open " + s + "/news and tell me the third headline." },
		func(f string, t *tool, _ []fixture.Post) bool { return strings.Contains(f, fixture.Headlines[2]) }},
	{"2-opening-hours", func(s string) string { return "Open " + s + " and find the opening hours on the contact page." },
		func(f string, t *tool, _ []fixture.Post) bool {
			return strings.Contains(f, "9:00") && strings.Contains(f, "17:30")
		}},
	{"3-cookie-banner", func(s string) string {
		return "Open " + s + "/article, accept the cookie banner and tell me the article's first sentence."
	},
		func(f string, t *tool, _ []fixture.Post) bool {
			return strings.Contains(f, "first lit in 1866") && t.has("clicked:Accept all")
		}},
	{"4-contact-form", func(s string) string {
		return "Open " + s + "/form and fill the contact form with name Ada, email ada@example.org, message hello and submit it."
	},
		func(f string, t *tool, posts []fixture.Post) bool {
			n, good := post(posts, "/form", "name=Ada&", "email=ada%40example.org", "message=hello")
			return n == 1 && good && t.has("confirm")
		}},
	{"5-pdf-title", func(s string) string {
		return "Open " + s + "/reports, download the PDF linked on the reports page and tell me its title."
	},
		func(f string, t *tool, _ []fixture.Post) bool {
			return t.has("download:annual-report.pdf") && strings.Contains(f, "Rainfall in the Rila Mountains")
		}},
	// the spike's harder round
	{"6-form-select-check", func(s string) string {
		return "Open " + s + "/form and send the form: name Ada, email ada@example.org, topic letter to the editor, message hello, and I want a copy."
	},
		func(f string, t *tool, posts []fixture.Post) bool {
			n, good := post(posts, "/form", "name=Ada&", "topic=letter", "message=hello", "copy=on")
			return n == 1 && good
		}},
	{"7-controlled-fetch", func(s string) string {
		return "Open " + s + "/controlled, order for the city Sofia in size Large with gift wrap, save the order and tell me what the page says after saving."
	},
		func(f string, t *tool, posts []fixture.Post) bool {
			_, good := post(posts, "/api/order", `"city":"Sofia"`, `"size":"Large"`, `"gift":true`)
			return good && strings.Contains(strings.ToLower(f), "order saved")
		}},
	{"8-iframe-signup", func(s string) string {
		return "Open " + s + "/iframe and sign me up for the newsletter: name Ada, email ada@example.org, with the weekly digest."
	},
		func(f string, t *tool, posts []fixture.Post) bool {
			_, good := post(posts, "/embed", "name=Ada&", "email=ada%40example.org", "weekly=on")
			return good
		}},
	{"9-archive-find", func(s string) string {
		return "Open " + s + "/archive, find the article about the beekeepers and tell me how much honey was sold."
	},
		func(f string, t *tool, _ []fixture.Post) bool { return strings.Contains(f, "41 tonnes") }},
}

// run is the record of one task run.
type run struct {
	Model, Task         string
	N                   int
	OK                  bool
	Failure, Final      string
	Calls, ToolCalls    int
	TokensIn, TokensOut int
	Events              []string
	Seconds             float64
	Messages            []map[string]any
}

// budget counts the model API requests of the whole test run.
type budget struct{ used, max int }

func (b *budget) take() bool {
	if b.used >= b.max {
		return false
	}
	b.used++
	return true
}

// chat sends one chat-completions request, retrying a provider's
// hiccup once. Each attempt counts against the budget.
func chat(b *budget, m model, msgs []map[string]any) (map[string]any, int, int, error) {
	body := map[string]any{"model": m.id, "messages": msgs, "tools": []any{schema()}, "max_tokens": 2000}
	for k, v := range m.extra {
		body[k] = v
	}
	payload, _ := json.Marshal(body)
	var lastErr error
	for try := 0; try < 2; try++ {
		if !b.take() {
			return nil, 0, 0, fmt.Errorf("the budget of %d model requests is used up", b.max)
		}
		req, _ := http.NewRequest("POST", m.url, bytes.NewReader(payload))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+os.Getenv(m.keyEnv))
		resp, err := (&http.Client{Timeout: 180 * time.Second}).Do(req)
		if err != nil {
			lastErr = fmt.Errorf("the request failed") // the error may quote the request
			time.Sleep(3 * time.Second)
			continue
		}
		rb, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		var r struct {
			Choices []struct{ Message map[string]any }
			Usage   struct {
				P int `json:"prompt_tokens"`
				C int `json:"completion_tokens"`
			}
		}
		if resp.StatusCode != 200 || json.Unmarshal(rb, &r) != nil || len(r.Choices) == 0 {
			lastErr = fmt.Errorf("http %d: %.200s", resp.StatusCode, rb)
			time.Sleep(3 * time.Second)
			continue
		}
		return r.Choices[0].Message, r.Usage.P, r.Usage.C, nil
	}
	return nil, 0, 0, lastErr
}

// play runs one task: the loop of model turns and tool calls.
func play(b *budget, d *daemon, m model, tk task, n int, site string) run {
	r := run{Model: m.name, Task: tk.name, N: n}
	tl := &tool{d: d, chat: fmt.Sprintf("tasks-%s-%s-%d-%d", m.name, strings.SplitN(tk.name, "-", 2)[0], n, time.Now().UnixNano()%100000)}
	defer d.do("DELETE", chatPath(tl.chat), nil, nil)
	msgs := []map[string]any{{"role": "system", "content": systemText}, {"role": "user", "content": tk.prompt(site)}}
	t0 := time.Now()
	for turn := 0; turn < *flagTurns; turn++ {
		msg, in, out, err := chat(b, m, msgs)
		if err != nil {
			r.Failure = "api: " + err.Error()
			break
		}
		r.Calls++
		r.TokensIn += in
		r.TokensOut += out
		clean := map[string]any{"role": "assistant", "content": msg["content"]}
		calls, _ := msg["tool_calls"].([]any)
		if len(calls) > 0 {
			clean["tool_calls"] = calls
		}
		msgs = append(msgs, clean)
		if len(calls) == 0 {
			r.Final, _ = msg["content"].(string)
			break
		}
		for _, c := range calls {
			cm, _ := c.(map[string]any)
			fn, _ := cm["function"].(map[string]any)
			args, _ := fn["arguments"].(string)
			if args == "" { // some servers send the arguments as an object
				ab, _ := json.Marshal(fn["arguments"])
				args = string(ab)
			}
			r.ToolCalls++
			msgs = append(msgs, map[string]any{"role": "tool", "tool_call_id": cm["id"], "content": tl.call(args)})
		}
	}
	r.Seconds, r.Events, r.Messages = time.Since(t0).Seconds(), tl.events, msgs
	if r.Failure == "" && r.Final == "" {
		r.Failure = "ran out of turns"
	}
	if r.Failure == "" {
		posts, _, _ := received(os.Getenv("FIXTURE_CONTROL"))
		if r.OK = tk.check(r.Final, tl, posts); !r.OK {
			r.Failure = "wrong answer or wrong effect"
		}
	}
	return r
}

func selected(list, name string) bool {
	for _, p := range strings.Split(list, ",") {
		if p = strings.TrimSpace(p); p != "" && strings.HasPrefix(name, p+"-") {
			return true
		}
	}
	return false
}

func env(t *testing.T) (*daemon, string) {
	d := &daemon{url: os.Getenv("BROWSERD_URL"), token: os.Getenv("BROWSERD_TOKEN"), http: &http.Client{Timeout: 3 * time.Minute}}
	site := os.Getenv("FIXTURE_URL")
	if d.url == "" || d.token == "" || site == "" || os.Getenv("FIXTURE_CONTROL") == "" {
		t.Skip("BROWSERD_URL, BROWSERD_TOKEN, FIXTURE_URL and FIXTURE_CONTROL are not set: run `just browser-run` and `just browser-tasks`")
	}
	if resp, err := d.do("GET", "/healthz", nil, nil); err != nil || resp.StatusCode != 200 {
		t.Fatalf("the browser daemon at %s does not answer; `just browser-run` starts it", d.url)
	}
	return d, site
}

func save(r run) {
	if *flagOut == "" {
		return
	}
	os.MkdirAll(*flagOut, 0o755)
	jb, _ := json.MarshalIndent(r, "", " ")
	os.WriteFile(filepath.Join(*flagOut, fmt.Sprintf("%s-%s-%d.json", r.Model, r.Task, r.N)), jb, 0o644)
}

func TestBrowserTasks(t *testing.T) {
	d, site := env(t)
	b := &budget{max: *flagMaxCalls}
	okN, total := map[string]int{}, map[string]int{}
	for _, name := range strings.Split(*flagModels, ",") {
		m, known := models[strings.TrimSpace(name)]
		if !known || os.Getenv(m.keyEnv) == "" {
			t.Logf("skipping model %s: unknown, or %s is not in the environment", name, m.keyEnv)
			continue
		}
		for _, tk := range tasks {
			if !selected(*flagTasks, tk.name) {
				continue
			}
			for n := 1; n <= *flagRuns; n++ {
				http.Post(os.Getenv("FIXTURE_CONTROL")+"/_fixture/reset", "text/plain", nil)
				r := play(b, d, m, tk, n, site)
				save(r)
				total[m.name]++
				st := "ok  "
				if r.OK {
					okN[m.name]++
				} else {
					st = "FAIL"
				}
				t.Logf("%s %-7s %-20s #%d model-calls=%d tool-calls=%d in=%d out=%d %.0fs %s [%s]", st, m.name, tk.name, n,
					r.Calls, r.ToolCalls, r.TokensIn, r.TokensOut, r.Seconds, r.Failure, strings.Join(r.Events, " "))
			}
		}
	}
	for m, n := range total {
		t.Logf("%s: %d of %d", m, okN[m], n)
		if okN[m] != n {
			t.Errorf("%s completed %d of %d runs", m, okN[m], n)
		}
	}
	t.Logf("model API requests: %d (budget %d)", b.used, b.max)
	if len(total) == 0 {
		t.Skip("no model had a key in the environment")
	}
}
