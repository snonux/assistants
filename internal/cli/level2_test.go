package cli

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// level2Server is a fake server of API level 2: just the routes the
// commands of level2.go call, answering as docs/API.md says.
type level2Server struct {
	*fakeServer
	api          int
	sharesOn     bool
	bodies       map[string]map[string]any // route → the last JSON body
	unread       string                    // the "chats" array of GET /api/unread
	revoked      []string
	busy         bool
	markdownOnly bool
}

func newLevel2Server(t *testing.T) *level2Server {
	s := &level2Server{api: 2, sharesOn: true, bodies: map[string]map[string]any{}, unread: `[]`}
	mux := http.NewServeMux()
	body := func(route string, r *http.Request) {
		var b map[string]any
		_ = json.NewDecoder(r.Body).Decode(&b)
		s.bodies[route] = b
	}
	mux.HandleFunc("GET /api/info", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"name": "assistants", "api": s.api, "shares": s.sharesOn})
	})
	mux.HandleFunc("GET /api/bots", func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"bots":[{"id":"bot-1","name":"Ada","model":"p/m","last_chat":"chat-2","unread":1}]}`)
	})
	mux.HandleFunc("GET /api/bots/{bot}/chats", func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"chats":[{"id":"chat-2","name":"New\u001b[2J est","messages":4,"unread":true},{"id":"chat-1","name":"Older","messages":2}]}`)
	})
	mux.HandleFunc("GET /api/bots/{bot}/chats/{chat}/messages", func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"id":"chat-2","entries":[
			{"id":"e1","type":"message","message":{"role":"user","content":"first"}},
			{"id":"e2","type":"message","message":{"role":"assistant","content":"one"}},
			{"id":"e3","type":"message","message":{"role":"user","content":"second"}},
			{"id":"e4","type":"message","message":{"role":"assistant","content":"two"}}]}`)
	})
	mux.HandleFunc("POST /api/bots/{bot}/chats/{chat}/fork", func(w http.ResponseWriter, r *http.Request) {
		body("fork "+r.PathValue("chat"), r)
		if s.busy {
			w.WriteHeader(409)
			io.WriteString(w, `{"error":"a run is in flight","code":"busy"}`)
			return
		}
		w.WriteHeader(201)
		io.WriteString(w, `{"chat":{"id":"chat-9","forked_from":"chat-2"},"text":"second","attachments":[{"id":"up1","name":"a.png","kind":"image"}]}`)
	})
	mux.HandleFunc("GET /api/bots/{bot}/chats/{chat}/export", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("format") == "html" {
			if s.markdownOnly {
				w.WriteHeader(http.StatusBadRequest)
				io.WriteString(w, `{"error":"The only export format is md.","code":"bad_request"}`)
				return
			}
			io.WriteString(w, "<!doctype html><p>Newest</p>\n")
			return
		}
		w.Header().Set("Content-Disposition", `attachment; filename="../New est.md"`)
		io.WriteString(w, "# Newest\ntools="+r.URL.Query().Get("tools")+"\n")
	})
	mux.HandleFunc("GET /api/unread", func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"chats":`+s.unread+`}`)
	})
	mux.HandleFunc("POST /api/shares", func(w http.ResponseWriter, r *http.Request) {
		body("share", r)
		w.WriteHeader(201)
		io.WriteString(w, `{"id":"s1","path":"/s/s1","title":"Newest","messages":2}`)
	})
	mux.HandleFunc("GET /api/shares", func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"shares":[{"id":"s1","path":"/s/s1","url":"https://pub.example.org/s/s1","title":"Newest","created":"2026-12-19T10:00:00Z","messages":2}]}`)
	})
	mux.HandleFunc("DELETE /api/shares/{id}", func(w http.ResponseWriter, r *http.Request) {
		s.revoked = append(s.revoked, r.PathValue("id"))
		io.WriteString(w, `{}`)
	})
	s.fakeServer = newFakeServer(t) // sets the environment; its own server is replaced
	s.srv.Config.Handler = mux
	return s
}

// run runs the command and returns stdout, stderr and the exit code.
func run(args ...string) (string, string, int) {
	var out, errOut bytes.Buffer
	code := Main(args, strings.NewReader(""), &out, &errOut)
	return out.String(), errOut.String(), code
}

func TestUnreadIsEmptyWhenAllIsRead(t *testing.T) {
	s := newLevel2Server(t)
	if out, errOut, code := run("unread"); out != "" || errOut != "" || code != 0 {
		t.Fatalf("out %q, err %q, code %d", out, errOut, code)
	}
	s.unread = `[{"bot":"bot-1","bot_name":"Ada","chat":"chat-2","name":"","last_preview":"It is\n42"}]`
	if out, _, _ := run("unread"); out != "Ada\tIt is 42\tbot-1/chat-2\n" {
		t.Errorf("out %q", out)
	}
	if out, _, _ := run("unread", "--count"); out != "1\n" {
		t.Errorf("count %q", out)
	}
}

func TestChatsAndBotsMarkUnread(t *testing.T) {
	newLevel2Server(t)
	out, _, code := run("chats", "Ada")
	if code != 0 || !strings.Contains(out, "• chat-2") || !strings.Contains(out, "  chat-1") || strings.Contains(out, "\x1b") {
		t.Errorf("chats: %q (%d)", out, code)
	}
	if out, _, _ := run("bots", "list"); !strings.Contains(out, "• 1 unread") {
		t.Errorf("bots list: %q", out)
	}
	if out, _, _ := run("bots", "show", "Ada"); !strings.Contains(out, "est  • unread") || strings.Contains(out, "Older  •") {
		t.Errorf("bots show: %q", out)
	}
}

func TestForkPrintsTheChatAndTheText(t *testing.T) {
	s := newLevel2Server(t)
	out, errOut, code := run("fork", "Ada", "last")
	if code != 0 || out != "chat-9\nsecond\n" || !strings.Contains(errOut, "a.png") {
		t.Fatalf("out %q, err %q, code %d", out, errOut, code)
	}
	if got := s.bodies["fork chat-2"]["entry"]; got != "e3" { // "last" is the bot's last chat; the default entry the last question
		t.Errorf("forked at %v", got)
	}
	run("fork", "Ada", "chat-1", "--entry", "e1")
	if got := s.bodies["fork chat-1"]["entry"]; got != "e1" {
		t.Errorf("forked at %v", got)
	}
	s.busy = true
	if _, errOut, code := run("fork", "Ada", "last"); code != exitError || !strings.Contains(errOut, "wait until the answer is finished") {
		t.Errorf("busy: %q (%d)", errOut, code)
	}
}

func TestExportToStdoutAndFile(t *testing.T) {
	newLevel2Server(t)
	if out, _, code := run("export", "Ada", "last", "--tools"); code != 0 || out != "# Newest\ntools=1\n" {
		t.Errorf("out %q (%d)", out, code)
	}
	if out, _, code := run("export", "Ada", "last", "--format", "html"); code != 0 || !strings.HasPrefix(out, "<!doctype html>") {
		t.Errorf("HTML export %q (%d)", out, code)
	}
	if _, _, code := run("export", "Ada", "last", "--format", "pdf"); code != exitUsage {
		t.Errorf("invalid format returned %d", code)
	}
	file := filepath.Join(t.TempDir(), "chat.md")
	if out, _, code := run("export", "Ada", "chat-1", "-o", file); code != 0 || out != "" {
		t.Errorf("out %q (%d)", out, code)
	}
	if data, _ := os.ReadFile(file); string(data) != "# Newest\ntools=\n" {
		t.Errorf("file %q", data)
	}
}

func TestExportReportsOldServersMarkdownOnlyError(t *testing.T) {
	s := newLevel2Server(t)
	s.markdownOnly = true
	if out, errOut, code := run("export", "Ada", "last", "--format", "html"); code != exitError ||
		out != "" || !strings.Contains(errOut, "The only export format is md.") {
		t.Errorf("out %q, err %q, code %d", out, errOut, code)
	}
}

func TestSharePrintsOnlyTheLink(t *testing.T) {
	s := newLevel2Server(t)
	out, errOut, code := run("share", "Ada", "last", "--days", "7", "--photos", "--title", "T")
	if code != 0 || out != s.srv.URL+"/s/s1\n" || !strings.Contains(errOut, "Anyone with this link") {
		t.Fatalf("out %q, err %q, code %d", out, errOut, code)
	}
	b := s.bodies["share"]
	if e, _ := json.Marshal(b["entries"]); string(e) != `["e3","e4"]` || b["expires_days"] != 7.0 || b["photos"] != true || b["title"] != "T" {
		t.Errorf("body %v", b)
	}
	run("share", "Ada", "last", "--entry", "e2") // an answer: with its question
	if e, _ := json.Marshal(s.bodies["share"]["entries"]); string(e) != `["e1","e2"]` {
		t.Errorf("entries %s", e)
	}
	run("share", "Ada", "last", "--all")
	if _, has := s.bodies["share"]["entries"]; has {
		t.Errorf("--all sent entries: %v", s.bodies["share"])
	}
	if _, _, code := run("share", "Ada", "last", "--all", "--last-answer"); code != exitUsage {
		t.Errorf("two selections: code %d", code)
	}
	if out, _, _ := run("shares"); !strings.Contains(out, "https://pub.example.org/s/s1") || !strings.Contains(out, "stays") {
		t.Errorf("shares: %q", out)
	}
	if run("shares", "rm", "s1"); len(s.revoked) != 1 || s.revoked[0] != "s1" {
		t.Errorf("revoked %v", s.revoked)
	}
}

func TestOldServerAndSharesOffAreSaid(t *testing.T) {
	s := newLevel2Server(t)
	s.sharesOn = false
	if _, errOut, code := run("share", "Ada", "last"); code != exitError || !strings.Contains(errOut, "no public links") {
		t.Errorf("shares off: %q (%d)", errOut, code)
	}
	s.api = 1
	for _, cmd := range []string{"unread", "fork", "export", "chats", "shares"} {
		if _, errOut, code := run(cmd, "Ada", "last"); code != exitError || !strings.Contains(errOut, "too old") {
			t.Errorf("%s on an old server: %q (%d)", cmd, errOut, code)
		}
	}
}

func TestSpeakCommandIsAList(t *testing.T) {
	_, lists, err := parseTOMLLists(`speak_command = ["spd-say", '-e', "a \"b\""] # mine`)
	if err != nil || strings.Join(lists["speak_command"], "|") != `spd-say|-e|a "b"` {
		t.Errorf("lists %q, %v", lists, err)
	}
	for _, bad := range []string{`x = ["a" "b"]`, `x = ["a"`, `x = ["a"] y`, `x = [1]`} {
		if _, _, err := parseTOMLLists(bad); err == nil {
			t.Errorf("%s: no error", bad)
		}
	}
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	_ = os.MkdirAll(filepath.Dir(configFile()), 0o700)
	_ = os.WriteFile(configFile(), []byte(`speak_command = "espeak-ng --stdin"`), 0o600)
	if _, err := readConfigFile(); err == nil || !strings.Contains(err.Error(), "must be a list") {
		t.Errorf("a shell line was accepted: %v", err)
	}
}

func TestAskSpeaksTheAnswer(t *testing.T) {
	f := newFakeServer(t)
	f.onPrompt = answer("**Hello** there. ", "See `x`.")
	said := filepath.Join(t.TempDir(), "said")
	script := filepath.Join(t.TempDir(), "speak.sh")
	_ = os.WriteFile(script, []byte("#!/bin/sh\ncat > \"$1\"\n"), 0o700)
	_ = os.MkdirAll(filepath.Dir(configFile()), 0o700)
	_ = os.WriteFile(configFile(), []byte(`speak_command = ["`+script+`", "`+said+`"]`), 0o600)
	if out, errOut, code := run("ask", "--speak", "--quiet", "hi"); code != 0 || !strings.Contains(out, "Hello") {
		t.Fatalf("out %q, err %q, code %d", out, errOut, code)
	}
	if data, _ := os.ReadFile(said); string(data) != "Hello there.\nSee x.\n" {
		t.Errorf("said %q", data)
	}
}
