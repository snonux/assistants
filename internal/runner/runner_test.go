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

const (
	bot   = "11111111-1111-4111-8111-111111111111"
	botB  = "33333333-3333-4333-8333-333333333333"
	chatA = "44444444-4444-4444-8444-444444444444"
)

// privileged: the tests run as the runner does in its container, as
// uid 0 with CAP_SETUID and CAP_SETGID (`just runner-test`), and every
// bot gets a uid of its own. Elsewhere (`go test`) nothing can switch
// users: the same tests then check the paths and the protocol, and
// skip what only the kernel can show.
var privileged bool

func TestMain(m *testing.M) {
	if os.Geteuid() == 0 && canSwitch() {
		self := cred{uid: RunnerUID, gid: ReaderGID, groups: []int{ReaderGID}}
		if err := noNewPrivs(); err != nil {
			panic(err)
		}
		if err := dropRoot(self); err != nil {
			panic(err)
		}
		privileged = true
	}
	os.Exit(m.Run())
}

// defaultPi prints its arguments, a secret-looking variable and who it
// is, then echoes stdin.
const defaultPi = "#!/bin/sh\nprintf '{\"args\":\"%s\",\"key\":\"%s\",\"cwd\":\"%s\",\"temporary\":\"%s\",\"uid\":\"%s\",\"home\":\"%s\",\"tmp\":\"%s\"}\\n' " +
	"\"$*\" \"$LEAK_ME\" \"$PWD\" \"$ASSISTANTS_TEMPORARY\" \"$(id -u):$(id -g):$(id -G)\" \"$HOME\" \"$TMPDIR\"\nexec cat\n"

// newServer lays out a runner in a temporary directory; temp adds the
// scratch of the temporary chats.
func newServer(t *testing.T, temp bool) *Server {
	t.Helper()
	dir := t.TempDir()
	// The bots pass through here as other users.
	for d := dir; d != filepath.Dir(d) && strings.HasPrefix(d, os.TempDir()+"/"); d = filepath.Dir(d) {
		_ = os.Chmod(d, 0o711)
	}
	s := &Server{
		Home: filepath.Join(dir, "home"), Config: filepath.Join(dir, "config"),
		Scratch: filepath.Join(dir, "scratch"), PiBin: filepath.Join(dir, "pi"),
		Proxy: "http://127.0.0.1:1", Grace: 300 * time.Millisecond,
	}
	if privileged {
		s.sw = switcher{on: true, self: cred{uid: RunnerUID, gid: ReaderGID, groups: []int{ReaderGID}}}
		s.BotUsers, s.PeerUID = true, RunnerUID // the test is the "server"
	}
	dirs := []string{s.Home, filepath.Join(s.Config, "pi"), filepath.Join(s.Config, "skills", "bots")}
	if temp {
		s.Temp = filepath.Join(dir, "temp")
		dirs = append(dirs, s.Temp, filepath.Join(s.Config, "pi", "extensions"))
	}
	for _, d := range dirs {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []string{"models.json", "settings.json"} {
		if err := os.WriteFile(filepath.Join(s.Config, "pi", f), []byte("{}"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if temp {
		if err := os.WriteFile(filepath.Join(s.Config, "pi", "extensions", tempShellExtension), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	setPi(t, s, defaultPi)
	t.Cleanup(func() { s.sweep(t) })
	return s
}

// sweep removes what the bots own, as them: the test's own cleanup is
// the runner's uid and could not.
func (s *Server) sweep(t *testing.T) {
	if !privileged {
		return
	}
	root, err := os.OpenRoot(s.Home) // the server's own is closed by now
	if err != nil {
		return
	}
	defer root.Close()
	for _, dir := range []string{"bots", "trash/chats", "trash"} {
		entries, _ := os.ReadDir(filepath.Join(s.Home, dir))
		for _, e := range entries {
			if err := s.removeOwned(root, dir+"/"+e.Name()); err != nil && e.Name() != "chats" {
				t.Logf("sweep: %v", err)
			}
		}
	}
	for _, dir := range []string{s.Scratch, s.Temp} {
		if dir != "" {
			_ = s.empty(dir)
		}
	}
}

func setPi(t *testing.T, s *Server, script string) {
	t.Helper()
	_ = os.Remove(s.PiBin)
	if err := os.WriteFile(s.PiBin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
}

// serve starts s on a socket and waits until it answers.
func serve(t *testing.T, s *Server) *Client {
	t.Helper()
	sock := filepath.Join(filepath.Dir(s.Home), "r.sock")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go s.Serve(l)
	c := &Client{Socket: sock}
	for i := 0; i < 200; i++ {
		if _, err := c.BotUsers(); err == nil {
			return c
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("the runner does not answer")
	return nil
}

func start(t *testing.T) (*Client, *Server) {
	t.Helper()
	s := newServer(t, false)
	t.Setenv("LEAK_ME", "sk-secret")
	return serve(t, s), s
}

// startTemp is start with a scratch for temporary chats, in which a
// runner before this one left something.
func startTemp(t *testing.T) (*Client, *Server) {
	t.Helper()
	s := newServer(t, true)
	if err := os.MkdirAll(filepath.Join(s.Temp, "left-over", "workspace"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.Temp, "left-over", "workspace", "artifact.txt"), []byte("temporary"), 0o644); err != nil {
		t.Fatal(err)
	}
	c := serve(t, s)
	// The bot's directory is there, as the bot store makes it with the bot.
	if err := c.Mkdir("bots/" + bot + "/memory"); err != nil {
		t.Fatal(err)
	}
	return c, s
}

// first starts a pi and returns the line its stand-in prints.
func first(t *testing.T, c *Client, sp *Spawn) string {
	t.Helper()
	p, err := c.Spawn(sp)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Kill()
	line, _ := bufio.NewReader(p).ReadString('\n')
	return line
}

// The browser's switches reach pi's environment with the chat's
// ticket, and only together with it; a skill that is not on the config
// volume is left out instead of failing the start.
func TestSpawnBrowserEnvAndMissingSkill(t *testing.T) {
	s := newServer(t, false)
	ticket := "0123456789abcdef0123456789abcdef"
	env := strings.Join(s.env(&Spawn{Skills: []string{"oura", "mail", "mail-send"}, Browser: true, Vault: true, Ticket: ticket}, "/s"), "\n")
	for _, want := range []string{"ASSISTANTS_MAIL_SEND=1", "ASSISTANTS_MAIL=1", "ASSISTANTS_OURA=1", "ASSISTANTS_BROWSER=1", "ASSISTANTS_VAULT=1", "ASSISTANTS_TICKET=" + ticket} {
		if !strings.Contains(env, want) {
			t.Errorf("want %s in the environment:\n%s", want, env)
		}
	}
	for _, sp := range []*Spawn{{Skills: []string{"oura", "mail"}}, {Browser: true}, {Vault: true, Ticket: ticket}, {}} {
		if env := strings.Join(s.env(sp, "/s"), "\n"); strings.Contains(env, "BROWSER") || strings.Contains(env, "VAULT") || strings.Contains(env, "OURA") || strings.Contains(env, "MAIL") {
			t.Errorf("%+v: %s", sp, env)
		}
	}
	// The ticket alone names the chat to the other tool routes.
	if env := strings.Join(s.env(&Spawn{Ticket: ticket}, "/s"), "\n"); !strings.Contains(env, "ASSISTANTS_TICKET="+ticket) {
		t.Errorf("no ticket without the browser: %s", env)
	}
	if err := (&Spawn{Bot: bot, SessionID: bot, Model: "m", Ticket: "x; rm -rf"}).Validate(); err == nil {
		t.Error("a ticket that is not hex was taken")
	}
	args := strings.Join(s.args(&Spawn{Bot: bot, SessionID: bot, Model: "m", Skills: []string{"bots", "browse"}}, "/a", "/s"), " ")
	if !strings.Contains(args, "/skills/bots") || strings.Contains(args, "/skills/browse") {
		t.Errorf("args: %s", args)
	}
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
	// It works in the bot's directory, which is also its HOME, and its
	// temporary files have a place of the bot's own.
	botDir := s.Home + "/bots/" + bot
	for _, want := range []string{`"cwd":"` + botDir + `"`, `"home":"` + botDir + `"`, `"tmp":"` + s.Scratch + "/" + bot + `/tmp"`} {
		if !strings.Contains(first, want) {
			t.Errorf("no %s in: %s", want, first)
		}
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
	if left, _ := filepath.Glob(s.Scratch + "/*/pi-*"); len(left) != 0 {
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

// The server's file operations: only in the places the runner writes,
// and a chat moves to its bot's trash and nowhere else.
func TestFileOps(t *testing.T) {
	c, s := start(t)
	mem := "bots/" + bot + "/MEMORY.md"
	if err := c.Write(mem, []byte("hello")); err != nil {
		t.Fatal(err)
	}
	if err := c.Write("bots/"+bot+"/sessions/a.jsonl", []byte("{}")); err != nil {
		t.Fatal(err)
	}
	if err := c.Rename("bots/"+bot+"/sessions/a.jsonl", "trash/chats/"+bot+"/a.jsonl"); err != nil {
		t.Fatal(err)
	}
	if data, _ := s.read(t, "trash/chats/"+bot+"/a.jsonl"); data != "{}" {
		t.Errorf("after the move to the trash: %q", data)
	}
	if err := c.Remove(mem); err != nil {
		t.Fatal(err)
	}
	if err := c.Write("uploads/"+chatA+"/a.txt", []byte("x")); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"../escape", "/etc/x", "", "planted", "bots/x/y", ".assistants/users.json", "trash/x/y", "uploads/x"} {
		if err := c.Write(p, []byte("x")); err == nil {
			t.Errorf("wrote %q", p)
		}
	}
	// Nothing moves from one bot to another, and no bot's directory is
	// removed or renamed but by its deletion.
	_ = c.Mkdir("bots/" + botB + "/memory")
	for _, mv := range [][2]string{
		{"bots/" + bot + "/x", "bots/" + botB + "/x"}, {"bots/" + bot, "bots/" + botB + "/in"},
		{"bots/" + bot + "/x", "uploads/" + chatA + "/x"}, {"bots/" + bot, "trash/chats/" + bot},
	} {
		if err := c.Rename(mv[0], mv[1]); err == nil {
			t.Errorf("moved %s to %s", mv[0], mv[1])
		}
	}
	if err := c.Remove("bots/" + bot); err == nil {
		t.Error("removed a bot's directory")
	}
	// A symlink that leaves the home is not followed.
	outside := t.TempDir()
	_ = os.Chmod(outside, 0o777)
	s.plant(t, bot, outside, "link")
	if err := c.Write("bots/"+bot+"/link/file", []byte("x")); err == nil {
		t.Error("wrote through an escaping symlink")
	}
}

// read returns a file of the home as the server would see it: as the
// server's uid with the runner's group.
func (s *Server) read(t *testing.T, name string) (string, error) {
	t.Helper()
	var data []byte
	err := s.sw.as(cred{uid: ServerUID, gid: ServerUID, groups: []int{ReaderGID}}, func() (err error) {
		data, err = s.root.ReadFile(name)
		return err
	})
	return string(data), err
}

// plant makes a symlink in a bot's directory the way the bot would: as
// the bot.
func (s *Server) plant(t *testing.T, botID, target, name string) {
	t.Helper()
	uid, err := s.uidOf(botID, false)
	if err != nil {
		t.Fatal(err)
	}
	gate, err := s.openGate(s.root, "bots/"+botID, uid, false)
	if err != nil {
		t.Fatal(err)
	}
	defer gate.Close()
	if err := s.sw.as(s.bot(uid), func() error { return gate.Symlink(target, name) }); err != nil {
		t.Fatal(err)
	}
}

// What a bot is offered reaches the extension as variables of pi's
// environment, set per process from the spawn request and from nothing
// else.
func TestEnvSwitches(t *testing.T) {
	s := &Server{Home: "/home/agent", Config: "/config", Proxy: "http://127.0.0.1:8081"}
	plain := strings.Join(s.env(&Spawn{Bot: bot, Web: true}, "/s"), "\n")
	if strings.Contains(plain, "ASSISTANTS_IMAGES") || strings.Contains(plain, "ASSISTANTS_RESEARCH_SOURCES") || !strings.Contains(plain, "ASSISTANTS_WEB=1") {
		t.Errorf("a plain spawn: %s", plain)
	}
	full := strings.Join(s.env(&Spawn{Bot: bot, Images: true, ResearchSources: 6}, "/s"), "\n")
	for _, want := range []string{"ASSISTANTS_IMAGES=1", "ASSISTANTS_RESEARCH_SOURCES=6", "ASSISTANTS_WEB=0"} {
		if !strings.Contains(full, want) {
			t.Errorf("no %s in: %s", want, full)
		}
	}
	if err := (&Spawn{Bot: bot, SessionID: bot, Model: "m", ResearchSources: 100000}).Validate(); err == nil {
		t.Error("an absurd source limit was accepted")
	}
}

const tempChat = "22222222-2222-4222-8222-222222222222"

// A temporary chat's pi keeps its session in the scratch, under the
// chat's id, and keeps its working directory and home with the chat.
// What a runner before this one left there is gone.
func TestTemporarySpawnUsesTheScratch(t *testing.T) {
	c, s := startTemp(t)
	if left, _ := os.ReadDir(s.Temp); len(left) != 0 {
		t.Fatalf("the scratch was not emptied at the start: %v", left)
	}
	setPi(t, s, strings.Replace(defaultPi, "#!/bin/sh\n", "#!/bin/sh\nprintf 'requested file' > report.txt\n", 1))
	dir := filepath.Join(s.Temp, tempChat, "session")
	work := filepath.Join(s.Temp, tempChat, "workspace")
	line := first(t, c, &Spawn{Bot: bot, SessionID: tempChat, Model: "m", Temp: true, ExcludeTools: []string{"grep", "find"}})
	for _, want := range []string{"--session-dir " + dir + " ", "--session-id " + tempChat, `"temporary":"1"`,
		"--exclude-tools grep,find,bash", "-e " + filepath.Join(s.Config, "pi", "extensions", "temporary-shell.ts"),
		`"cwd":"` + work + `"`, `"home":"` + work + `"`, `"tmp":"` + filepath.Join(s.Temp, tempChat, "tmp") + `"`} {
		if !strings.Contains(line, want) {
			t.Errorf("no %q in: %s", want, line)
		}
	}
	if _, err := s.root.Stat("bots/" + bot + "/sessions"); err == nil {
		t.Error("a temporary chat made the bot's sessions directory")
	}
	if data, err := os.ReadFile(filepath.Join(work, "report.txt")); err != nil || string(data) != "requested file" {
		t.Fatalf("relative output in workspace: %q, %v", data, err)
	}
	if _, err := s.root.Stat("bots/" + bot + "/report.txt"); !os.IsNotExist(err) {
		t.Fatalf("relative output in persistent home: %v", err)
	}
	// A chat that has a file is continued from it, in the scratch.
	again := first(t, c, &Spawn{Bot: bot, SessionID: tempChat, SessionFile: "2026_" + tempChat + ".jsonl", Model: "m", Temp: true})
	if !strings.Contains(again, "--session "+dir+"/2026_"+tempChat+".jsonl") {
		t.Errorf("continued: %s", again)
	}
	// An ordinary spawn is told nothing of the kind.
	if plain := first(t, c, &Spawn{Bot: bot, SessionID: bot, Model: "m", ExcludeTools: []string{"grep", "find"}}); !strings.Contains(plain, `"temporary":""`) ||
		strings.Contains(plain, s.Temp) || strings.Contains(plain, "--exclude-tools grep,find,bash") ||
		strings.Contains(plain, "temporary-shell.ts") || !strings.Contains(plain, "--exclude-tools grep,find") {
		t.Errorf("an ordinary spawn: %s", plain)
	}
	if err := c.Temp(tempChat).Remove(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(work); !os.IsNotExist(err) {
		t.Errorf("workspace after removal: %v", err)
	}
	if data, err := s.root.ReadFile("bots/" + bot + "/report.txt"); err != nil || string(data) != "requested file" {
		t.Errorf("ordinary output after removal: %q, %v", data, err)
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

func TestTemporarySpawnRequiresShellGuard(t *testing.T) {
	s := newServer(t, true)
	if err := os.Remove(filepath.Join(s.Config, "pi", "extensions", tempShellExtension)); err != nil {
		t.Fatal(err)
	}
	cmd, err := s.command(&Spawn{Temp: true}, RunnerUID, s.Scratch, s.Config)
	if cmd != nil || err == nil || !strings.Contains(err.Error(), "temporary shell guard") {
		t.Fatalf("command without the temporary shell guard: %v, %v", cmd, err)
	}
}

func TestGroupSpawnAllowsOnlyModels(t *testing.T) {
	c, s := startTemp(t)
	sp := &Spawn{Bot: bot, Model: "m", SessionID: tempChat, Temp: true, Group: true}
	args := first(t, c, sp)
	for _, want := range []string{"--no-tools", "--no-mcp", "-e " + filepath.Join(s.Config, "pi", "extensions", tempShellExtension), "mac-studio-sim/index.ts"} {
		if !strings.Contains(args, want) {
			t.Errorf("missing %q: %s", want, args)
		}
	}
	for _, unwanted := range []string{"assistants.ts", "mcp.ts", "--skill", "--prompt-template"} {
		if strings.Contains(args, unwanted) {
			t.Errorf("unwanted %q: %s", unwanted, args)
		}
	}
	sp.Ticket = strings.Repeat("a", 32)
	if _, err := c.Spawn(sp); err == nil {
		t.Fatal("group spawn accepted a tool ticket")
	}
	sp.Ticket, sp.Temp = "", false
	if _, err := c.Spawn(sp); err == nil {
		t.Fatal("group spawn accepted persistent storage")
	}
}

// The server writes a temporary chat's uploads into that chat's
// directory and nowhere else, only once the chat was begun for a bot,
// and removes the directory when the chat ends.
func TestTemporaryFileOps(t *testing.T) {
	c, s := startTemp(t)
	temp := c.Temp(tempChat)
	if err := temp.Write("uploads/u1/note.txt", []byte("x")); err == nil {
		t.Error("wrote into a temporary chat that was not begun")
	}
	if err := c.TempBegin(botB, tempChat); err == nil && privileged {
		t.Error("began a temporary chat for a bot that does not exist")
	}
	if err := c.TempBegin(bot, tempChat); err != nil {
		t.Fatal(err)
	}
	if err := temp.Write("uploads/u1/note.txt", []byte("hello")); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(filepath.Join(s.Temp, tempChat, "uploads/u1/note.txt")); string(data) != "hello" && !privileged {
		t.Fatalf("written: %q", data)
	}
	if entries, _ := os.ReadDir(filepath.Join(s.Home, "uploads")); len(entries) != 0 {
		t.Errorf("a temporary upload reached the home's uploads: %v", entries)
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
	uid, _ := s.uidOf(bot, false)
	if err := s.sw.as(s.bot(uid), func() error { return s.tempRoot.Symlink(s.Home, tempChat+"/link") }); err != nil {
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
	if _, err := os.Lstat(filepath.Join(s.Temp, tempChat)); !os.IsNotExist(err) {
		t.Errorf("after remove: %v", err)
	}
	// The wipe takes every chat, and leaves the directory (a mount point).
	_ = c.TempBegin(bot, tempChat)
	_ = temp.Write("uploads/u2/a.txt", []byte("x"))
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
	if err := c.TempBegin(bot, tempChat); err == nil {
		t.Error("a temporary chat was begun without a scratch")
	}
	if err := c.Temp(tempChat).Write("uploads/u/x.txt", []byte("x")); err == nil {
		t.Error("a temporary upload was stored without a scratch")
	}
	if entries, _ := os.ReadDir(filepath.Join(s.Home, "uploads")); len(entries) != 0 {
		t.Errorf("the home: %v", entries)
	}
}
