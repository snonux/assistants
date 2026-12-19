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

// startTemp is start with a scratch for temporary chats.
func startTemp(t *testing.T) (*Client, *Server) {
	t.Helper()
	dir := t.TempDir()
	s := &Server{
		Home: filepath.Join(dir, "home"), Config: filepath.Join(dir, "config"),
		Scratch: filepath.Join(dir, "scratch"), Temp: filepath.Join(dir, "temp"), PiBin: filepath.Join(dir, "pi"),
		Proxy: "http://127.0.0.1:1", Grace: 300 * time.Millisecond,
	}
	// The bot's directory is there, as the bot store makes it with the bot.
	for _, d := range []string{filepath.Join(s.Home, "bots", bot), filepath.Join(s.Config, "pi"), filepath.Join(s.Temp, "left-over", "session")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []string{"models.json", "settings.json"} {
		if err := os.WriteFile(filepath.Join(s.Config, "pi", f), []byte("{}"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	script := "#!/bin/sh\nprintf '{\"args\":\"%s\",\"temporary\":\"%s\",\"cwd\":\"%s\"}\\n' \"$*\" \"$ASSISTANTS_TEMPORARY\" \"$PWD\"\nexec cat\n"
	if err := os.WriteFile(s.PiBin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	sock := filepath.Join(dir, "r.sock")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go s.Serve(l)
	// Serve empties the scratch before it takes requests.
	c := &Client{Socket: sock}
	for i := 0; i < 100 && c.WipeTemp() != nil; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	return c, s
}

const tempChat = "22222222-2222-4222-8222-222222222222"

// A temporary chat's pi keeps its session in the scratch, under the
// chat's id, and is told that it is temporary; it still works in the
// bot's directory. What a runner before this one left there is gone.
func TestTemporarySpawnUsesTheScratch(t *testing.T) {
	c, s := startTemp(t)
	if left, _ := os.ReadDir(s.Temp); len(left) != 0 {
		t.Fatalf("the scratch was not emptied at the start: %v", left)
	}
	spawn := func(sp *Spawn) string {
		p, err := c.Spawn(sp)
		if err != nil {
			t.Fatal(err)
		}
		defer p.Kill()
		line, _ := bufio.NewReader(p).ReadString('\n')
		return line
	}
	dir := filepath.Join(s.Temp, tempChat, "session")
	first := spawn(&Spawn{Bot: bot, SessionID: tempChat, Model: "m", Temp: true})
	for _, want := range []string{"--session-dir " + dir + " ", "--session-id " + tempChat, `"temporary":"1"`, `"cwd":"` + s.Home + "/bots/" + bot} {
		if !strings.Contains(first, want) {
			t.Errorf("no %q in: %s", want, first)
		}
	}
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		t.Errorf("the chat's session directory: %v", err)
	}
	if _, err := os.Stat(filepath.Join(s.Home, "bots", bot, "sessions")); err == nil {
		t.Error("a temporary chat made the bot's sessions directory")
	}
	// A chat that has a file is continued from it, in the scratch.
	again := spawn(&Spawn{Bot: bot, SessionID: tempChat, SessionFile: "2026_" + tempChat + ".jsonl", Model: "m", Temp: true})
	if !strings.Contains(again, "--session "+dir+"/2026_"+tempChat+".jsonl") {
		t.Errorf("continued: %s", again)
	}
	// An ordinary spawn is told nothing of the kind.
	if plain := spawn(&Spawn{Bot: bot, SessionID: bot, Model: "m"}); !strings.Contains(plain, `"temporary":""`) || strings.Contains(plain, s.Temp) {
		t.Errorf("an ordinary spawn: %s", plain)
	}
	for _, bad := range []*Spawn{
		{Bot: bot, SessionFile: "x.jsonl", Model: "m", Temp: true},  // no id: no directory to keep it in
		{Bot: bot, SessionID: "../../home", Model: "m", Temp: true}, // the id becomes a path element
		{Bot: bot, SessionID: bot, SessionFile: "../x.jsonl", Model: "m", Temp: true},
	} {
		if _, err := c.Spawn(bad); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
}

// The server writes a temporary chat's uploads into that chat's
// directory and nowhere else, and removes the directory when the chat
// ends.
func TestTemporaryFileOps(t *testing.T) {
	c, s := startTemp(t)
	temp := c.Temp(tempChat)
	if err := temp.Write("uploads/u1/note.txt", []byte("hello")); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(s.Temp, tempChat, "uploads/u1/note.txt")
	if data, _ := os.ReadFile(file); string(data) != "hello" {
		t.Fatalf("written: %q", data)
	}
	if entries, _ := os.ReadDir(filepath.Join(s.Home, "bots", bot)); len(entries) != 0 {
		t.Errorf("a temporary upload reached the home: %v", entries)
	}
	if _, err := os.Stat(filepath.Join(s.Home, "uploads")); err == nil {
		t.Error("a temporary upload reached the home's uploads")
	}
	for _, p := range []string{"../other/x", "/etc/x", "", "."} {
		if err := temp.Write(p, []byte("x")); err == nil {
			t.Errorf("wrote %q", p)
		}
	}
	for _, id := range []string{"..", "../home", "a/b", "x"} {
		if err := c.Temp(id).Write("f", []byte("x")); err == nil {
			t.Errorf("wrote into the scratch of %q", id)
		}
		if err := c.Temp(id).Remove(); err == nil {
			t.Errorf("removed the scratch of %q", id)
		}
	}
	// A link a bot planted in the chat's directory leads nowhere.
	if err := os.Symlink(s.Home, filepath.Join(s.Temp, tempChat, "link")); err != nil {
		t.Fatal(err)
	}
	if err := temp.Write("link/file", []byte("x")); err == nil {
		t.Error("wrote through an escaping symlink")
	}
	// Nothing but write, convert and remove is offered there.
	if err := c.do(&Request{Op: "rename", Temp: tempChat, Path: "uploads", To: "x"}, nil); err == nil {
		t.Error("a rename in the scratch was taken")
	}
	if err := temp.Remove(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(s.Temp, tempChat)); !os.IsNotExist(err) {
		t.Errorf("after remove: %v", err)
	}
	// The wipe takes every chat, and leaves the directory (a mount point).
	_ = temp.Write("uploads/u2/a.txt", []byte("x"))
	_ = c.Temp(bot).Write("uploads/u3/b.txt", []byte("x"))
	if err := c.WipeTemp(); err != nil {
		t.Fatal(err)
	}
	if left, err := os.ReadDir(s.Temp); err != nil || len(left) != 0 {
		t.Errorf("after the wipe: %v %v", left, err)
	}
}

// A runner without a scratch starts no temporary chat and stores
// nothing for one: it must not fall back to the home.
func TestNoScratchNoTemporaryChats(t *testing.T) {
	c, s := start(t)
	if _, err := c.Spawn(&Spawn{Bot: bot, SessionID: tempChat, Model: "m", Temp: true}); err == nil {
		t.Error("a temporary chat was started without a scratch")
	}
	if err := c.Temp(tempChat).Write("uploads/u/x.txt", []byte("x")); err == nil {
		t.Error("a temporary upload was stored without a scratch")
	}
	if entries, _ := os.ReadDir(s.Home); len(entries) != 0 {
		t.Errorf("the home: %v", entries)
	}
}
