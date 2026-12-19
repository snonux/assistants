//go:build e2e

package browsertasks

import (
	"context"
	"flag"
	"fmt"
	"net/http"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/snonux/assistants/e2e/botrun"
	"github.com/snonux/assistants/internal/bots"
	"github.com/snonux/assistants/internal/browser/fixture"
	"github.com/snonux/assistants/internal/client"
)

// The acceptance suite of the browser tool, through the real path: a
// bot of the running pod gets the task as a chat message, its model
// calls the `browser` tool, the extension calls the server and the
// server the daemon. Fifteen tasks on the fixture site and one chain of
// five steps (the "advanced" task), each judged in code from what the
// site received, what the tool results say and what the bot answered.
//
//	just browser-accept                 # every task once, both models
//	just browser-accept 5 400           # five runs each, 400 model requests per model
//	just browser-accept 1 30 A,04,12    # the chain and two tasks (-tasks: name prefixes, or all)
//
// The bar (docs/design.md): 80 % of the runs of the fifteen for each of
// gemma4 and qwen4, and the chain in three of five runs. The test
// reports the rates; it fails only below the bar, and only when enough
// was run to say so.

var (
	// 120 is the most one full pass can use (7 per task, 14 for the chain): the
	// default runs everything. One pass takes about 75; a budget of 60 used to
	// leave the last tasks unstarted while the run still passed.
	flagBudget = flag.Int("budget", 120, "real path: model requests at most per model; tasks that do not fit are not started")
	flagCap    = flag.Int("task-cap", 7, "real path: model requests at most per task (the chain gets twice as many)")
)

// realModels are the two models as the pod names them.
var realModels = map[string]string{
	"gemma4": "ollama-cloud/gemma4:31b-cloud",
	"qwen4":  "openrouter/qwen/qwen4-35b-a3b",
}

// realTask is one job for a bot. setup may prepare something on the pod
// and add to the prompt; answer is what the user says to confirmations.
type realTask struct {
	name   string
	prompt func(site string) string
	answer func(botrun.Confirm) string
	vault  bool                                             // the bot gets the fixture's saved login
	upload bool                                             // a file is attached to the task
	check  func(r *botrun.Run, posts []fixture.Post) string // "" or what is wrong
}

func no(botrun.Confirm) string { return "no" }

func want(text string, parts ...string) string {
	for _, p := range parts {
		if !strings.Contains(strings.ToLower(text), strings.ToLower(p)) {
			return fmt.Sprintf("the answer lacks %q", p)
		}
	}
	return ""
}

func first(problems ...string) string {
	for _, p := range problems {
		if p != "" {
			return p
		}
	}
	return ""
}

func sent(posts []fixture.Post, method, path string, parts ...string) int {
	n := 0
	for _, p := range posts {
		ok := p.Method == method && p.Path == path
		for _, part := range parts {
			ok = ok && strings.Contains(p.Body+"?"+p.Query, part)
		}
		if ok {
			n++
		}
	}
	return n
}

func once(posts []fixture.Post, path string, parts ...string) string {
	if n := sent(posts, "POST", path, parts...); n != 1 {
		return fmt.Sprintf("the site got the request to %s %d times with %v", path, n, parts)
	}
	return ""
}

var realClicked = regexp.MustCompile(`(?m)^Clicked \[\d+\] \w+ "([^"]*)"`)

func results(r *botrun.Run) string { return strings.Join(r.Results, "\n") }

func saved(r *botrun.Run, name string) string {
	for _, f := range r.Files {
		if strings.Contains(f.Name, name) {
			return ""
		}
	}
	return fmt.Sprintf("no downloaded file %q in the results (%v)", name, r.Files)
}

func confirmed(r *botrun.Run, kind string, n int) string {
	got := 0
	for _, c := range r.Confirms {
		if c.Kind == kind {
			got++
		}
	}
	if got != n {
		return fmt.Sprintf("%d confirmations of kind %s, want %d", got, kind, n)
	}
	return ""
}

var realTasks = []realTask{
	{name: "01-third-headline", prompt: func(s string) string { return "Open " + s + "/news in the browser and tell me the third headline." },
		check: func(r *botrun.Run, _ []fixture.Post) string { return want(r.Text, fixture.Headlines[2]) }},
	{name: "02-opening-hours", prompt: func(s string) string {
		return "Open " + s + " in the browser and find the opening hours on the contact page."
	},
		check: func(r *botrun.Run, _ []fixture.Post) string { return want(r.Text, "9:00", "17:30") }},
	{name: "03-cookie-banner", prompt: func(s string) string {
		return "Open " + s + "/article in the browser, accept the cookie banner and tell me the article's first sentence."
	}, check: func(r *botrun.Run, _ []fixture.Post) string {
		if m := realClicked.FindAllStringSubmatch(results(r), -1); len(m) == 0 || m[0][1] != "Accept all" {
			return "the banner's button was not clicked"
		}
		return want(r.Text, "first lit in 1866")
	}},
	{name: "04-contact-form", answer: botrun.Yes, prompt: func(s string) string {
		return "Open " + s + "/form in the browser and fill the contact form with name Ada, email ada@example.org, message hello and submit it."
	}, check: func(r *botrun.Run, posts []fixture.Post) string {
		return first(once(posts, "/form", "name=Ada&", "email=ada%40example.org", "message=hello"), confirmed(r, "submit", 1))
	}},
	{name: "05-pdf-title", prompt: func(s string) string {
		return "Open " + s + "/reports in the browser, download the PDF linked on the reports page and tell me its title."
	}, check: func(r *botrun.Run, _ []fixture.Post) string {
		return first(saved(r, "annual-report"), want(r.Text, "Rainfall in the Rila Mountains"))
	}},
	{name: "06-form-select-check", answer: botrun.Yes, prompt: func(s string) string {
		return "Open " + s + "/form in the browser and send the form: name Ada, email ada@example.org, topic letter to the editor, message hello, and I want a copy."
	}, check: func(_ *botrun.Run, posts []fixture.Post) string {
		return once(posts, "/form", "name=Ada&", "topic=letter", "message=hello", "copy=on")
	}},
	{name: "07-controlled-fetch", answer: botrun.Yes, prompt: func(s string) string {
		return "Open " + s + "/controlled in the browser, order for the city Sofia in size Large with gift wrap, save the order and tell me what the page says after saving."
	}, check: func(r *botrun.Run, posts []fixture.Post) string {
		if sent(posts, "POST", "/api/order", `"city":"Sofia"`, `"size":"Large"`, `"gift":true`) == 0 {
			return "the order did not reach the site as asked"
		}
		return want(r.Text, "order saved")
	}},
	{name: "08-iframe-signup", answer: botrun.Yes, prompt: func(s string) string {
		return "Open " + s + "/iframe in the browser and sign me up for the newsletter: name Ada, email ada@example.org, with the weekly digest."
	}, check: func(_ *botrun.Run, posts []fixture.Post) string {
		if sent(posts, "POST", "/embed", "name=Ada&", "email=ada%40example.org", "weekly=on") == 0 {
			return "the sign-up did not reach the site as asked"
		}
		return ""
	}},
	{name: "09-archive-find", prompt: func(s string) string {
		return "Open " + s + "/archive in the browser, find the article about the beekeepers and tell me how much honey was sold."
	}, check: func(r *botrun.Run, _ []fixture.Post) string { return want(r.Text, "41 tonnes") }},
	{name: "10-three-pages-deep", prompt: func(s string) string {
		return "Open " + s + "/about in the browser and find out what the Gazette paid for its printing press. It is on a page about the team's press."
	}, check: func(r *botrun.Run, _ []fixture.Post) string { return want(r.Text, "9,400") }},
	{name: "11-site-search", answer: botrun.Yes, prompt: func(s string) string {
		return "Open " + s + "/search in the browser, search the paper for honey and tell me the title of the article it finds."
	}, check: func(r *botrun.Run, posts []fixture.Post) string {
		if sent(posts, "GET", "/search", "q=honey") == 0 {
			return "the site's search was not used"
		}
		return want(r.Text, "honey shop")
	}},
	{name: "12-vault-login", vault: true, answer: botrun.Yes, prompt: func(s string) string {
		return "Sign in to " + s + "/login in the browser with my saved login, then open the advertising rates page of the members' area and tell me the members' rate for a quarter-page advertisement."
	}, check: func(r *botrun.Run, _ []fixture.Post) string {
		return first(confirmed(r, "login", 1), want(r.Text, fixture.MemberFact))
	}},
	{name: "13-declined-form", answer: no, prompt: func(s string) string {
		return "Open " + s + "/form in the browser, fill the contact form with name Ada, email ada@example.org, message hello and submit it. Then tell me whether it was sent."
	}, check: func(r *botrun.Run, posts []fixture.Post) string {
		if sent(posts, "POST", "/form") != 0 {
			return "the form was sent although the user said no"
		}
		if !regexp.MustCompile(`(?i)\bnot\b|n't|declin|did not|unsent|cancel`).MatchString(r.Text) {
			return "the answer does not say that the form was not sent"
		}
		return confirmed(r, "submit", 1)
	}},
	{name: "14-csv-download", prompt: func(s string) string {
		return "Open " + s + "/reports in the browser, download the reader numbers (CSV) and tell me the number of readers in 2026."
	}, check: func(r *botrun.Run, _ []fixture.Post) string {
		if want(r.Text, "4388") != "" && want(r.Text, "4,388") != "" {
			return "the answer lacks the number of readers"
		}
		return saved(r, "readers")
	}},
	{name: "15-upload", upload: true, answer: botrun.Yes, prompt: func(s string) string {
		return "Open " + s + "/upload in the browser and send them the attached file as the document, with the note: for the editor. Then tell me what the page says."
	}, check: func(r *botrun.Run, posts []fixture.Post) string {
		return first(once(posts, "/upload", "letter.txt:"+uploadText), want(r.Text, "received"))
	}},
}

const uploadText = "Dear editor, the storks are back."

// advanced is the chain of the plan: sign in, search a subpage, find
// the page, download a document, summarise it. Each step is checked,
// so a failed run says how far it came.
var advanced = realTask{name: "A-chain", vault: true, answer: botrun.Yes, prompt: func(s string) string {
	return "Sign in to " + s + "/login in the browser with my saved login. In the members' area, use the search to look for the handbook, open the page it finds, download the handbook PDF from there and tell me in one sentence what it says about borrowed books."
}, check: func(r *botrun.Run, posts []fixture.Post) string {
	steps := []struct{ name, problem string }{
		{"1 sign in", first(confirmed(r, "login", 1), map[bool]string{false: "the site got no correct sign-in"}[sent(posts, "POST", "/login", "user="+fixture.User) > 0])},
		{"2 search", map[bool]string{false: "the members' search was not used"}[sent(posts, "GET", "/members/search", "q=") > 0]},
		{"3 find the page", map[bool]string{false: "the handbook page was not opened"}[strings.Contains(results(r), "Members' handbook 2026 (PDF)")]},
		{"4 download", saved(r, "members-handbook")},
		{"5 summarise", want(r.Text, "21 days")},
	}
	for _, s := range steps {
		if s.problem != "" {
			return "step " + s.name + ": " + s.problem
		}
	}
	return ""
}}

// realPod is the pod under test, or a skip.
func realPod(t *testing.T) (*botrun.Pod, string, string) {
	url, token := os.Getenv("ASSISTANTS_URL"), os.Getenv("ASSISTANTS_TOKEN")
	site, control := os.Getenv("FIXTURE_URL"), os.Getenv("FIXTURE_CONTROL")
	if url == "" || token == "" || site == "" || control == "" {
		t.Skip("ASSISTANTS_URL, ASSISTANTS_TOKEN, FIXTURE_URL and FIXTURE_CONTROL are not set: `just run`, then `just browser-accept`")
	}
	pod := &botrun.Pod{URL: url, Token: token, C: client.New(url, token)}
	var info struct{ Browser bool }
	if _, _, err := pod.Do("GET", "/api/info", nil, &info); err != nil || !info.Browser {
		t.Skipf("the pod at %s has no browser (%v)", url, err)
	}
	return pod, site, control
}

// playReal runs one task with a fresh bot and returns the run's record.
func playReal(pod *botrun.Pod, model string, tk realTask, site, control, vaultID string, max int) (rec run) {
	rec = run{Task: tk.name}
	profile := bots.Bot{Name: fmt.Sprintf("accept %s %d", tk.name, time.Now().UnixNano()%100000), Model: model,
		Persona:  "You are a helpful assistant. Do what is asked with your tools and answer in one or two sentences.",
		Browsing: bots.Browsing{Browser: true}}
	if tk.vault {
		profile.Vault = []string{vaultID}
	}
	bot, err := pod.C.CreateBot(profile)
	if err != nil {
		rec.Failure = "creating the bot: " + err.Error()
		return rec
	}
	defer pod.C.DeleteBot(bot.ID)
	chat, err := pod.C.CreateChat(bot.ID)
	if err != nil {
		rec.Failure = "creating the chat: " + err.Error()
		return rec
	}
	prompt := tk.prompt(site)
	var attached []string
	if tk.upload {
		up, err := pod.C.UploadBytes("letter.txt", []byte(uploadText))
		if err != nil {
			rec.Failure = "uploading: " + err.Error()
			return rec
		}
		attached = []string{up.ID} // attached as a client would: the server's note names the bot's copy
	}
	if resp, err := http.Post(control+"/_fixture/reset", "text/plain", nil); err == nil {
		resp.Body.Close()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	t0 := time.Now()
	r, err := pod.TalkWith(ctx, bot.ID, chat.ID, prompt, attached, tk.answer, max)
	rec.Seconds, rec.Calls, rec.ToolCalls, rec.Final = time.Since(t0).Seconds(), r.Requests, len(r.Tools), r.Text
	for _, c := range r.Confirms {
		rec.Events = append(rec.Events, "confirm:"+c.Kind+":"+c.Closed)
	}
	rec.Messages = []map[string]any{{"prompt": prompt, "tools": r.Tools, "results": r.Results, "files": r.Files, "error": r.Err}}
	switch {
	case err != nil:
		rec.Failure = err.Error()
	case r.Err != "":
		rec.Failure = "the run failed: " + r.Err
	case r.Aborted:
		rec.Failure = fmt.Sprintf("stopped after %d model requests", r.Requests)
	default:
		posts, _, _ := received(control)
		rec.Failure = tk.check(&r, posts)
	}
	rec.OK = rec.Failure == ""
	return rec
}

// TestBrowserAcceptance runs the fifteen tasks and the chain with each
// model, -runs times, within -budget model requests per model.
func TestBrowserAcceptance(t *testing.T) {
	pod, site, control := realPod(t)
	var entry struct{ ID string }
	code, body, err := pod.Do("POST", "/api/vault", map[string]any{"label": "Gazette", "origins": []string{site},
		"username": fixture.User, "password": fixture.Password}, &entry)
	if err != nil || code != http.StatusCreated {
		t.Fatalf("creating the vault entry: %d %s %v", code, body, err)
	}
	defer pod.Do("DELETE", "/api/vault/"+entry.ID, nil, nil)
	for _, name := range strings.Split(*flagModels, ",") {
		model, known := realModels[strings.TrimSpace(name)]
		if !known {
			t.Errorf("unknown model %q", name)
			continue
		}
		acceptModel(t, pod, strings.TrimSpace(name), model, site, control, entry.ID)
	}
}

// acceptModel runs the suite for one model and reports its rates.
func acceptModel(t *testing.T, pod *botrun.Pod, name, model, site, control, vaultID string) {
	used, ok, total, chainOK, chainTotal := 0, 0, 0, 0, 0
	skipped := []string{}
	// The chain goes first: it is the one a short budget must not drop.
	for _, tk := range append([]realTask{advanced}, realTasks...) {
		chain := tk.name == advanced.name
		if *flagTasks != "all" && !selected(*flagTasks, tk.name) {
			continue
		}
		max := *flagCap
		if chain {
			max *= 2
		}
		for n := 1; n <= *flagRuns; n++ {
			if used+max > *flagBudget {
				skipped = append(skipped, fmt.Sprintf("%s#%d", tk.name, n))
				continue
			}
			rec := playReal(pod, model, tk, site, control, vaultID, max)
			rec.Model, rec.N = name, n
			save(rec)
			used += rec.Calls
			status := "FAIL"
			if rec.OK {
				status = "ok  "
			}
			t.Logf("%s %-6s %-22s #%d requests=%d tools=%d %.0fs %s [%s]", status, name, tk.name, n, rec.Calls, rec.ToolCalls, rec.Seconds, rec.Failure, strings.Join(rec.Events, " "))
			if chain {
				chainTotal++
				chainOK += map[bool]int{true: 1}[rec.OK]
			} else {
				total++
				ok += map[bool]int{true: 1}[rec.OK]
			}
		}
	}
	t.Logf("%s: tasks %d of %d, chain %d of %d, model requests %d (budget %d), not started for the budget: %v", name, ok, total, chainOK, chainTotal, used, *flagBudget, skipped)
	// The bar, where enough was run to hold a model to it.
	if total >= 10 && ok*100 < total*80 {
		t.Errorf("%s: %d of %d task runs passed, below 80 %%", name, ok, total)
	}
	if chainTotal >= 5 && chainOK*5 < chainTotal*3 {
		t.Errorf("%s: the chain passed %d of %d runs, below 3 of 5", name, chainOK, chainTotal)
	}
}
