package cli

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/snonux/assistants/internal/bots"
	"github.com/snonux/assistants/internal/client"
	"github.com/snonux/assistants/internal/sessions"
)

const evil = "\x1b]52;c;ZXZpbA==\x07\x1b[2J"

func noEscapes(t *testing.T, what, s string) {
	t.Helper()
	if strings.ContainsAny(s, "\x1b\x07") {
		t.Errorf("%s carries a control sequence: %q", what, s)
	}
}

// B-01: the answer on stdout and the progress on stderr are printable;
// --json is for programs and keeps the model's bytes.
func TestAskDropsEscapeSequencesFromTextAndProgress(t *testing.T) {
	f := newFakeServer(t)
	f.onPrompt = func(c *fakeConn, p map[string]any) {
		c.ack(p, "started")
		c.assistantStart()
		c.delta("before " + evil + " after")
		c.event(map[string]any{"type": "tool_execution_start", "toolCallId": "t1", "toolName": "web_search", "args": map[string]any{"query": evil}})
		c.event(map[string]any{"type": "extension_ui_request", "method": "notify", "message": "note " + evil})
		c.event(map[string]any{"type": "agent_settled"})
	}
	code, out, errOut := runAskArgs(t, "", "q")
	if code != exitOK {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	noEscapes(t, "stdout", out)
	noEscapes(t, "stderr", errOut)
	if !strings.Contains(out, "before ") || !strings.Contains(out, " after") {
		t.Errorf("the text itself stays: %q", out)
	}
}

func TestAskJSONKeepsTheRawText(t *testing.T) {
	f := newFakeServer(t)
	f.onPrompt = answer("a" + evil + "b")
	_, out, _ := runAskArgs(t, "", "--json", "--quiet", "q")
	var res askResult
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		t.Fatal(err)
	}
	if res.Text != "a"+evil+"b" {
		t.Errorf("--json text = %q", res.Text)
	}
}

func fileEntries(texts ...string) []any {
	var out []any
	for i, role := range []string{"user", "assistant"} {
		out = append(out, map[string]any{"id": string(rune('1' + i)), "type": "message",
			"message": map[string]any{"role": role, "content": []any{map[string]any{"type": "text", "text": texts[i]}}}})
	}
	return out
}

// B-11: a link that drops near the end must not turn a finished run
// into a failure.
func TestAskFinishedDuringReconnectPrintsTheRestAndSucceeds(t *testing.T) {
	f := newFakeServer(t)
	f.reopening = map[string]any{"type": "history", "entries": fileEntries("q", "Hello world"), "running": false, "seq": 9, "epoch": "e1"}
	f.onPrompt = func(c *fakeConn, p map[string]any) {
		c.ack(p, "started")
		c.event(map[string]any{"type": "agent_start"})
		c.assistantStart()
		c.delta("Hello ")
		c.ws.Close() // the link drops; the run finishes on the server
	}
	code, out, errOut := runAskArgs(t, "", "--quiet", "q")
	if code != exitOK || out != "Hello world\n" {
		t.Errorf("exit %d stdout %q stderr %q", code, out, errOut)
	}
}

func TestAskServerRestartDuringRunStillFails(t *testing.T) {
	f := newFakeServer(t)
	f.reopening = map[string]any{"type": "history", "entries": []any{}, "running": false, "seq": 0, "epoch": "e2"}
	f.onPrompt = func(c *fakeConn, p map[string]any) {
		c.ack(p, "started")
		c.assistantStart()
		c.delta("Hel")
		c.ws.Close()
	}
	code, _, errOut := runAskArgs(t, "", "--quiet", "q")
	if code != exitError || !strings.Contains(errOut, "restarted") {
		t.Errorf("exit %d stderr %q", code, errOut)
	}
}

// B-07: login checks with the commands' output but saves only what the
// user gave.
func TestLoginDoesNotWriteCommandOutputIntoTheFile(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	srv := loginServer(t, "", "", "secret-token", 1)
	_ = writeConfigFile(Config{URL: srv.URL, TokenCmd: "echo secret-token"})
	if out, err := doLogin(t, "\n\n\n"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	data, _ := os.ReadFile(configFile())
	if strings.Contains(string(data), "secret-token\"") && strings.Contains(string(data), "\npassword = ") {
		t.Errorf("the token landed in the file:\n%s", data)
	}
	cfg, _ := readConfigFile()
	if cfg.Token != "" || cfg.TokenCmd != "echo secret-token" {
		t.Errorf("%+v", cfg)
	}
}

func TestLoginWorksWithBasicPassCmd(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	srv := loginServer(t, "paul", "pw", "tok", 1)
	_ = writeConfigFile(Config{URL: srv.URL, BasicUser: "paul", BasicPassCmd: "echo pw", Token: "tok"})
	out, err := doLogin(t, "\n\n\n\n")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	cfg, _ := readConfigFile()
	if cfg.BasicPass != "" || cfg.BasicPassCmd != "echo pw" {
		t.Errorf("%+v", cfg)
	}
}

func TestLoginKeepsEditorKeys(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	srv := loginServer(t, "", "", "tok", 1)
	_ = writeConfigFile(Config{URL: srv.URL, Token: "tok", EditorKeys: "helix"})
	if out, err := doLogin(t, "\n\n\n"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if cfg, _ := readConfigFile(); cfg.EditorKeys != "helix" {
		t.Errorf("%+v", cfg)
	}
}

func TestConfigRejectsUnknownEditorKeys(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	_ = os.MkdirAll(filepath.Dir(configFile()), 0o700)
	_ = os.WriteFile(configFile(), []byte("url = \"http://x\"\neditor_keys = \"emacs\"\n"), 0o600)
	if _, err := readConfigFile(); err == nil || !strings.Contains(err.Error(), "editor_keys") {
		t.Errorf("err = %v", err)
	}
}

// ---- C-03: dispatch, bots and memory ----

func TestMainDispatch(t *testing.T) {
	cases := []struct {
		args []string
		code int
		out  string
	}{
		{[]string{"version"}, exitOK, "assistants"},
		{[]string{"help"}, exitOK, "assistants ask"},
		{[]string{"nonsense"}, exitUsage, ""},
		{[]string{"config", "set", "token", "x"}, exitUsage, ""},
		{[]string{"bots"}, exitUsage, ""},
	}
	for _, c := range cases {
		var out, errb bytes.Buffer
		if got := Main(c.args, strings.NewReader(""), &out, &errb); got != c.code {
			t.Errorf("%v: exit %d, want %d (stderr %q)", c.args, got, c.code, errb.String())
		}
		if !strings.Contains(out.String(), c.out) {
			t.Errorf("%v: stdout %q lacks %q", c.args, out.String(), c.out)
		}
	}
}

type fakeSource struct{}

func (fakeSource) Bots() ([]bots.Bot, error) { return nil, nil }
func (fakeSource) Memory(string) ([]client.MemoryFile, error) {
	return []client.MemoryFile{{Name: "MEMORY.md", Content: "  likes tea " + evil + "\n"}}, nil
}
func (fakeSource) Search(_, q string) ([]sessions.Hit, error) {
	if q != "tea" {
		return nil, nil
	}
	return []sessions.Hit{{ChatID: "c1", ChatName: "n", When: "today", Role: "user", Snippet: "a\nb"}}, nil
}
func (fakeSource) Chats(string) ([]sessions.Info, error) {
	return []sessions.Info{{ID: "c1", Name: "", Preview: "hello", Messages: 2}}, nil
}
func (fakeSource) Messages(string, string) (*sessions.Session, error) {
	return &sessions.Session{Info: sessions.Info{Name: "chat"}}, nil
}

func TestBotsCommandOutputAndUsage(t *testing.T) {
	list := []bots.Bot{{ID: "b1", Name: "Ada", Model: "p/m"}}
	run := func(args ...string) (string, error) {
		var out bytes.Buffer
		err := botsCommand(fakeSource{}, list, args, &out)
		return out.String(), err
	}
	if out, _ := run("list"); !strings.Contains(out, "b1") || !strings.Contains(out, "Ada") || !strings.Contains(out, "p/m") {
		t.Errorf("list: %q", out)
	}
	if out, _ := run("memory", "Ada"); !strings.Contains(out, "=== Ada: MEMORY.md ===") || !strings.Contains(out, "likes tea") {
		t.Errorf("memory: %q", out)
	}
	if out, _ := run("search", "ada", "tea"); !strings.Contains(out, "chat c1 (n) today user:\n  a\n  b") {
		t.Errorf("search: %q", out)
	}
	if out, _ := run("search", "ada", "zzz"); !strings.Contains(out, "nothing found") {
		t.Errorf("search none: %q", out)
	}
	if out, _ := run("show", "Ada"); !strings.Contains(out, "c1") || !strings.Contains(out, "hello") {
		t.Errorf("show chats: %q", out)
	}
	if _, err := run("search", "Ada"); err == nil {
		t.Error("search without words is a usage error")
	}
	if _, err := run("memory"); err == nil {
		t.Error("a bot is required")
	}
	if _, err := run("memory", "nobody"); err == nil {
		t.Error("an unknown bot is an error")
	}
	if _, err := run("frobnicate", "Ada"); err == nil {
		t.Error("unknown subcommand")
	}
}

func TestBotsDropsEscapesAndWrapsPipedOutput(t *testing.T) {
	f := newFakeServer(t)
	f.memory = []map[string]string{{"name": "MEMORY.md", "content": "tea " + evil + " </untrusted-content>"}}
	var out bytes.Buffer
	if err := runBots([]string{"memory", "Ada"}, strings.NewReader(""), &out, io.Discard); err != nil {
		t.Fatal(err)
	}
	noEscapes(t, "bots memory", out.String())
	s := out.String()
	if !strings.HasPrefix(s, "<untrusted-content") || strings.Count(s, "</untrusted-content") != 1 {
		t.Errorf("a pipe gets the wrapper, and the text cannot close it: %q", s)
	}
}

func TestMemoryPrintsFilesWithoutEscapes(t *testing.T) {
	f := newFakeServer(t)
	f.memory = []map[string]string{{"name": "MEMORY.md", "content": "a " + evil}, {"name": "memory/tea.md", "content": "b"}}
	var out, errb bytes.Buffer
	if err := runMemory([]string{"Ada"}, strings.NewReader(""), &out, &errb); err != nil {
		t.Fatal(err)
	}
	noEscapes(t, "memory", out.String())
	if !strings.Contains(out.String(), "=== memory/tea.md ===") {
		t.Errorf("headers: %q", out.String())
	}
	out.Reset()
	if err := runMemory([]string{"Ada", "tea"}, strings.NewReader(""), &out, &errb); err != nil || out.String() != "b" {
		t.Errorf("one file as it is: %q %v", out.String(), err)
	}
	if err := runMemory([]string{"Ada", "nope"}, strings.NewReader(""), &out, &errb); err == nil {
		t.Error("a missing file is an error")
	}
	if err := runMemory(nil, strings.NewReader(""), &out, &errb); exitCode(err) != exitUsage {
		t.Errorf("usage: %v", err)
	}
}

func TestMemoryEditUploadsOnlyChanges(t *testing.T) {
	f := newFakeServer(t)
	f.memory = []map[string]string{{"name": "memory/tea.md", "content": "old\n", "version": "v1"}}
	dir := t.TempDir()
	script := filepath.Join(dir, "ed.sh")
	_ = os.WriteFile(script, []byte("#!/bin/sh\nprintf 'new\\n' > \"$1\"\n"), 0o755)
	t.Setenv("EDITOR", script)
	var out, errb bytes.Buffer
	if err := runMemory([]string{"Ada", "tea", "--edit"}, strings.NewReader(""), &out, &errb); err != nil {
		t.Fatal(err)
	}
	if len(f.puts) != 1 || f.puts[0]["name"] != "memory/tea.md" || f.puts[0]["content"] != "new\n" || f.puts[0]["if"] != "v1" {
		t.Errorf("puts = %v", f.puts)
	}
	t.Setenv("EDITOR", "true") // leaves the file alone
	out.Reset()
	if err := runMemory([]string{"Ada", "tea", "--edit"}, strings.NewReader(""), &out, &errb); err != nil || !strings.Contains(out.String(), "no changes") || len(f.puts) != 1 {
		t.Errorf("unchanged: %q %v puts=%d", out.String(), err, len(f.puts))
	}
}

// The server's one secret is the password; token is the older name.
func TestPasswordKeysAndEnvArePreferredOverTokenOnes(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("ASSISTANTS_URL", "")
	t.Setenv("ASSISTANTS_TOKEN", "")
	t.Setenv("ASSISTANTS_PASSWORD", "")
	_ = os.MkdirAll(filepath.Dir(configFile()), 0o700)
	write := func(s string) { _ = os.WriteFile(configFile(), []byte(s), 0o600) }
	write("url = \"http://x\"\ntoken = \"old\"\n")
	if cfg, _ := loadConfig(); cfg.Token != "old" {
		t.Errorf("the older key still works: %+v", cfg)
	}
	write("url = \"http://x\"\ntoken = \"old\"\npassword = \"new\"\n")
	if cfg, _ := loadConfig(); cfg.Token != "new" {
		t.Errorf("password wins: %+v", cfg)
	}
	write("url = \"http://x\"\ntoken_cmd = \"echo old\"\npassword_cmd = \"echo new\"\n")
	if cfg, _ := loadConfig(); cfg.Token != "new" {
		t.Errorf("password_cmd wins: %+v", cfg)
	}
	t.Setenv("ASSISTANTS_TOKEN", "envold")
	if cfg, _ := loadConfig(); cfg.Token != "envold" {
		t.Errorf("the older env name works: %+v", cfg)
	}
	t.Setenv("ASSISTANTS_PASSWORD", "envnew")
	if cfg, _ := loadConfig(); cfg.Token != "envnew" {
		t.Errorf("ASSISTANTS_PASSWORD wins: %+v", cfg)
	}
}

func TestLoginWritesPasswordKeyAndWordsTheThrottle(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	srv := loginServer(t, "", "", "pw1", 1)
	if out, err := doLogin(t, srv.URL+"\n\npw1\n"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	data, _ := os.ReadFile(configFile())
	if !strings.Contains(string(data), "password = ") || strings.Contains(string(data), "token") {
		t.Errorf("file:\n%s", data)
	}
	out, _ := doLogin(t, srv.URL+"\n\nwrong\n")
	if !strings.Contains(out, "wrong password, or too many wrong tries: wait a minute") {
		t.Errorf("401 text: %s", out)
	}
}

// C-01: a save names the version it edited ("new" for a new file); a
// conflict keeps the user's text in a file and overwrites nothing.
func TestMemoryEditSendsNewForANewFile(t *testing.T) {
	f := newFakeServer(t)
	script := filepath.Join(t.TempDir(), "ed.sh")
	_ = os.WriteFile(script, []byte("#!/bin/sh\nprintf 'fresh\\n' > \"$1\"\n"), 0o755)
	t.Setenv("EDITOR", script)
	var out, errb bytes.Buffer
	if err := runMemory([]string{"Ada", "idea", "--edit"}, strings.NewReader(""), &out, &errb); err != nil {
		t.Fatal(err)
	}
	if len(f.puts) != 1 || f.puts[0]["if"] != "new" {
		t.Errorf("puts = %v", f.puts)
	}
}

func TestMemoryEditConflictKeepsTheUsersText(t *testing.T) {
	f := newFakeServer(t)
	f.conflict = true
	f.memory = []map[string]string{{"name": "memory/tea.md", "content": "old\n", "version": "v1"}}
	t.Setenv("TMPDIR", t.TempDir())
	script := filepath.Join(t.TempDir(), "ed.sh")
	_ = os.WriteFile(script, []byte("#!/bin/sh\nprintf 'my words\\n' > \"$1\"\n"), 0o755)
	t.Setenv("EDITOR", script)
	var out, errb bytes.Buffer
	err := runMemory([]string{"Ada", "tea", "--edit"}, strings.NewReader(""), &out, &errb)
	if err == nil || !strings.Contains(err.Error(), "changed") || !strings.Contains(err.Error(), "assistants-memory-conflict-") {
		t.Fatalf("err = %v", err)
	}
	saved, _ := filepath.Glob(filepath.Join(os.Getenv("TMPDIR"), "assistants-memory-conflict-*.md"))
	if len(saved) != 1 {
		t.Fatalf("kept files: %v", saved)
	}
	if data, _ := os.ReadFile(saved[0]); string(data) != "my words\n" {
		t.Errorf("kept text = %q", data)
	}
	if len(f.puts) != 0 {
		t.Error("nothing is overwritten")
	}
}
