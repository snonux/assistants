package runner

import (
	"bufio"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const bot = "11111111-1111-4111-8111-111111111111"

// start runs a runner whose "pi" is a shell script: it prints its
// arguments and a secret-looking variable, then echoes stdin.
func start(t *testing.T) (*Client, *Server) {
	t.Helper()
	dir := t.TempDir()
	s := &Server{
		Home: filepath.Join(dir, "home"), Config: filepath.Join(dir, "config"),
		Scratch: filepath.Join(dir, "scratch"), PiBin: filepath.Join(dir, "pi"),
		Proxy: "http://127.0.0.1:1", Grace: 300 * time.Millisecond,
	}
	for _, d := range []string{s.Home, filepath.Join(s.Config, "pi")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []string{"models.json", "settings.json"} {
		if err := os.WriteFile(filepath.Join(s.Config, "pi", f), []byte("{}"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	script := "#!/bin/sh\nprintf '{\"args\":\"%s\",\"key\":\"%s\",\"cwd\":\"%s\"}\\n' \"$*\" \"$LEAK_ME\" \"$PWD\"\nexec cat\n"
	if err := os.WriteFile(s.PiBin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LEAK_ME", "sk-secret")
	sock := filepath.Join(dir, "r.sock")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go s.Serve(l)
	return &Client{Socket: sock}, s
}

func TestSpawnPipesAndReportsExit(t *testing.T) {
	c, s := start(t)
	p, err := c.Spawn(&Spawn{Bot: bot, SessionID: bot, Model: "ollama-cloud/gemma4:31b-cloud", Skills: []string{"bots"}})
	if err != nil {
		t.Fatal(err)
	}
	br := bufio.NewReader(p)
	first, _ := br.ReadString('\n')
	if !strings.Contains(first, "--mode rpc") || !strings.Contains(first, "--skill "+s.Config+"/skills/bots") {
		t.Errorf("args: %s", first)
	}
	if strings.Contains(first, "sk-secret") {
		t.Error("the runner's environment reached pi")
	}
	if !strings.Contains(first, `"cwd":"`+s.Home+"/bots/"+bot) {
		t.Errorf("cwd: %s", first)
	}
	if _, err := p.Write([]byte("{\"type\":\"ping\"}\n")); err != nil {
		t.Fatal(err)
	}
	if echo, _ := br.ReadString('\n'); echo != "{\"type\":\"ping\"}\n" {
		t.Errorf("echo: %q", echo)
	}
	p.Close() // stdin EOF: cat exits
	last, _ := br.ReadString('\n')
	var exit Exit
	if json.Unmarshal([]byte(last), &exit) != nil || exit.Type != "runner_exit" || exit.Code != 0 {
		t.Errorf("exit record: %q", last)
	}
	// The per-process agent dir is gone with the process.
	if left, _ := os.ReadDir(s.Scratch); len(left) != 0 {
		t.Errorf("scratch not cleaned: %v", left)
	}
}

func TestSpawnRejectsFlagsAndPaths(t *testing.T) {
	c, _ := start(t)
	bad := []*Spawn{
		{Bot: "../x", SessionID: bot, Model: "m"},
		{Bot: bot, SessionID: bot, Model: "--api-key"},
		{Bot: bot, SessionFile: "../../etc/passwd.jsonl", Model: "m"},
		{Bot: bot, SessionID: bot, Model: "m", Skills: []string{"../x"}},
		{Bot: bot, SessionID: bot, Model: "m", Thinking: "-e /tmp/x.ts"},
		{Bot: bot, Model: "m"},
	}
	for _, sp := range bad {
		if _, err := c.Spawn(sp); err == nil {
			t.Errorf("accepted %+v", sp)
		}
	}
}

func TestFileOps(t *testing.T) {
	c, s := start(t)
	if err := c.Write("bots/x/MEMORY.md", []byte("hello")); err != nil {
		t.Fatal(err)
	}
	if err := c.Rename("bots/x", "trash/x"); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(filepath.Join(s.Home, "trash/x/MEMORY.md")); string(data) != "hello" {
		t.Errorf("after rename: %q", data)
	}
	if err := c.Remove("trash"); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"../escape", "/etc/x", ""} {
		if err := c.Write(p, []byte("x")); err == nil {
			t.Errorf("wrote %q", p)
		}
	}
	// A symlink that leaves the home is not followed.
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(s.Home, "link")); err != nil {
		t.Fatal(err)
	}
	if err := c.Write("link/file", []byte("x")); err == nil {
		t.Error("wrote through an escaping symlink")
	}
}

// What a bot is offered reaches the extension as variables of pi's
// environment, set per process from the spawn request and from nothing
// else.
func TestEnvSwitches(t *testing.T) {
	s := &Server{Home: "/home/agent", Config: "/config", Proxy: "http://127.0.0.1:8081"}
	plain := strings.Join(s.env(&Spawn{Bot: bot, Web: true}), "\n")
	if strings.Contains(plain, "ASSISTANTS_IMAGES") || strings.Contains(plain, "ASSISTANTS_RESEARCH_SOURCES") || !strings.Contains(plain, "ASSISTANTS_WEB=1") {
		t.Errorf("a plain spawn: %s", plain)
	}
	full := strings.Join(s.env(&Spawn{Bot: bot, Images: true, ResearchSources: 6}), "\n")
	for _, want := range []string{"ASSISTANTS_IMAGES=1", "ASSISTANTS_RESEARCH_SOURCES=6", "ASSISTANTS_WEB=0"} {
		if !strings.Contains(full, want) {
			t.Errorf("no %s in: %s", want, full)
		}
	}
	if err := (&Spawn{Bot: bot, SessionID: bot, Model: "m", ResearchSources: 100000}).Validate(); err == nil {
		t.Error("an absurd source limit was accepted")
	}
}
