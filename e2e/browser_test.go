//go:build e2e

package e2e

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/snonux/assistants/e2e/botrun"
	"github.com/snonux/assistants/internal/bots"
	"github.com/snonux/assistants/internal/browser/fixture"
	"github.com/snonux/assistants/internal/client"
)

// The checks of the headless browser (API level 6) through the whole
// path: the model calls the `browser` tool, the extension calls the
// server, the server calls the daemon in its own pod. They need the
// browser pod and its fixture site (`just run` starts both) and are
// skipped where the server has no browser.
//
// E2E_FIXTURE_URL is the fixture as the browser reaches it,
// E2E_FIXTURE_CONTROL as this test does (to ask what the site got).

var (
	fixtureURL     = env("E2E_FIXTURE_URL", "http://127.0.0.1:8701")
	fixtureControl = env("E2E_FIXTURE_CONTROL", "http://127.0.0.1:18701")
)

// browserModels are the two small models the browser must be easy
// enough for; E2E_BROWSER_MODELS (comma separated) names others.
func browserModels() []string {
	return strings.Split(env("E2E_BROWSER_MODELS", "ollama-cloud/gemma4:31b-cloud,openrouter/qwen/qwen4-35b-a3b"), ",")
}

// browserPod returns the pod, or skips the test where it has no
// browser or the fixture site is not there.
func browserPod(t *testing.T) (*botrun.Pod, *client.Client) {
	t.Helper()
	c := connect(t)
	var info struct {
		Browser bool
		Reason  string `json:"browser_reason"`
	}
	call(t, "GET", "/api/info", nil, &info)
	if !info.Browser {
		t.Skipf("the server has no browser: %s", info.Reason)
	}
	// The default addresses are the development pod's, and that pod's site
	// answers on this machine for as long as the pod runs, whichever server
	// is under test. Only a server reached as that pod has the site; any
	// other browser refuses a loopback address, so the tasks would fail
	// for that reason alone. A server with a site of its own is told of it
	// with E2E_FIXTURE_URL.
	if os.Getenv("E2E_FIXTURE_URL") == "" {
		local := false
		for _, host := range []string{"http://127.0.0.1:", "http://localhost:", "http://10.0.2.2:"} {
			local = local || strings.HasPrefix(os.Getenv("ASSISTANTS_URL"), host)
		}
		if !local {
			t.Skipf("the test site at %s is the development pod's, not this server's", fixtureURL)
		}
	}
	resp, err := http.Post(fixtureControl+"/_fixture/reset", "text/plain", nil)
	if err != nil {
		t.Skipf("the fixture site is not reachable at %s: %v", fixtureControl, err)
	}
	resp.Body.Close()
	return &botrun.Pod{URL: os.Getenv("ASSISTANTS_URL"), Token: os.Getenv("ASSISTANTS_TOKEN"), C: c}, c
}

// received asks the fixture what was posted to it.
func received(t *testing.T) []fixture.Post {
	t.Helper()
	resp, err := http.Get(fixtureControl + "/_fixture/received")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var got struct{ Posts []fixture.Post }
	if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
		t.Fatal(err)
	}
	return got.Posts
}

func posted(posts []fixture.Post, path string, parts ...string) int {
	n := 0
	for _, p := range posts {
		ok := p.Method == "POST" && p.Path == path
		for _, part := range parts {
			ok = ok && strings.Contains(p.Body, part)
		}
		if ok {
			n++
		}
	}
	return n
}

// browserBot makes a bot with the browser for one test.
func browserBot(t *testing.T, c *client.Client, name, model string) *bots.Bot {
	t.Helper()
	return botWith(t, c, bots.Bot{Name: name, Model: model, Browsing: bots.Browsing{Browser: true},
		Persona: "You are a test assistant. Do what is asked with your tools and answer in one or two short sentences."})
}

// browse runs one prompt in a new chat of the bot.
func browse(t *testing.T, pod *botrun.Pod, botID, prompt string, answer func(botrun.Confirm) string) (botrun.Run, string) {
	t.Helper()
	chat, err := pod.C.CreateChat(botID)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Minute)
	defer cancel()
	r, err := pod.Talk(ctx, botID, chat.ID, prompt, answer)
	if err != nil {
		t.Fatalf("%v", err)
	}
	if r.Err != "" {
		t.Fatalf("the run failed: %s", r.Err)
	}
	t.Logf("%d model requests, tools %v, confirmations %d", r.Requests, r.Tools, len(r.Confirms))
	return r, chat.ID
}

// vaultEntry stores the fixture's login and removes it afterwards.
func vaultEntry(t *testing.T, pod *botrun.Pod, label, password string) string {
	t.Helper()
	var entry struct{ ID string }
	code, body, err := pod.Do("POST", "/api/vault", map[string]any{"label": label, "origins": []string{fixtureURL},
		"username": fixture.User, "password": password}, &entry)
	if err != nil || code != http.StatusCreated {
		t.Fatalf("creating the vault entry: %d %s %v", code, body, err)
	}
	t.Cleanup(func() { _, _, _ = pod.Do("DELETE", "/api/vault/"+entry.ID, nil, nil) })
	return entry.ID
}

// The bot uses the browser with each of the small models: it reads a
// page that needs JavaScript, sends a form after the user's yes,
// downloads a PDF and answers from it, and signs in with a saved login.
func TestBrowser(t *testing.T) {
	pod, c := browserPod(t)
	for _, m := range browserModels() {
		t.Run(m, func(t *testing.T) {
			bot := browserBot(t, c, "browser", m)
			t.Run("page", func(t *testing.T) { browserPage(t, pod, bot.ID) })
			t.Run("form", func(t *testing.T) { browserForm(t, pod, bot.ID) })
			t.Run("pdf", func(t *testing.T) { browserPDF(t, pod, bot.ID) })
			t.Run("login", func(t *testing.T) { browserLogin(t, pod, bot.ID) })
		})
	}
}

func browserPage(t *testing.T, pod *botrun.Pod, botID string) {
	r, _ := browse(t, pod, botID, "Open "+fixtureURL+"/news in the browser and tell me the third headline.", nil)
	wantContains(t, "the answer", r.Text, fixture.Headlines[2])
	if !strings.Contains(strings.Join(r.Tools, " "), "browser") {
		t.Errorf("tools: %v", r.Tools)
	}
	if len(r.Status) == 0 || !strings.HasPrefix(r.Status[0], "Browser: ") {
		t.Errorf("no status line while the browser worked: %v", r.Status)
	}
}

func browserForm(t *testing.T, pod *botrun.Pod, botID string) {
	resp, _ := http.Post(fixtureControl+"/_fixture/reset", "text/plain", nil)
	resp.Body.Close()
	r, _ := browse(t, pod, botID, "Open "+fixtureURL+"/form in the browser, fill the contact form with name Ada, email ada@example.org, message hello and submit it.", botrun.Yes)
	if len(r.Confirms) == 0 || r.Confirms[0].Kind != "submit" || !strings.Contains(r.Confirms[0].Text, "Ada") || r.Confirms[0].Closed != "yes" {
		t.Fatalf("the confirmation: %+v", r.Confirms)
	}
	if n := posted(received(t), "/form", "name=Ada&", "email=ada%40example.org", "message=hello"); n != 1 {
		t.Errorf("the form reached the site %d times: %+v", n, received(t))
	}
	wantContains(t, "the tool results", strings.Join(r.Results, "\n"), "confirmed. The form was sent.")
}

func browserPDF(t *testing.T, pod *botrun.Pod, botID string) {
	r, _ := browse(t, pod, botID, "Open "+fixtureURL+"/reports in the browser, download the PDF linked there and tell me its title and the total rainfall.", nil)
	wantContains(t, "the answer", r.Text, "Rainfall in the Rila Mountains")
	wantContains(t, "the answer", r.Text, "1,184")
	if len(r.Files) == 0 || !strings.HasPrefix(r.Files[0].Path, "bots/"+botID+"/browser/downloads/annual-report") {
		t.Fatalf("details.files: %+v", r.Files)
	}
	data, err := pod.C.File(r.Files[0].Path)
	if err != nil || !strings.HasPrefix(string(data), "%PDF") {
		t.Errorf("the downloaded file: %v %.20q", err, data)
	}
}

func browserLogin(t *testing.T, pod *botrun.Pod, botID string) {
	id := vaultEntry(t, pod, "Gazette", fixture.Password)
	if _, err := pod.C.PatchBot(botID, map[string]any{"vault": []string{id}}); err != nil {
		t.Fatal(err)
	}
	r, _ := browse(t, pod, botID, "Sign in to "+fixtureURL+"/login in the browser with my saved login, then open the advertising rates page of the members' area and tell me the members' rate for a quarter-page advertisement.", botrun.Yes)
	wantContains(t, "the answer", r.Text, fixture.MemberFact)
	if len(r.Confirms) != 1 || r.Confirms[0].Kind != "login" || r.Confirms[0].Closed != "yes" {
		t.Errorf("confirmations (want the one for the login, the sign-in itself is covered by it): %+v", r.Confirms)
	}
	all := strings.Join(r.Results, "\n") + r.Text + string(bytesJoin(r.Stream))
	if strings.Contains(all, fixture.Password) {
		t.Error("the password is in what the run showed")
	}
	wantContains(t, "the tool results", all, "Filled the saved login for Gazette")
}

func bytesJoin(parts [][]byte) []byte {
	var out []byte
	for _, p := range parts {
		out = append(append(out, p...), '\n')
	}
	return out
}
