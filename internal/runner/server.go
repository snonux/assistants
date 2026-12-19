package runner

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math/rand/v2"
	"net"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strconv"
	"sync"
	"syscall"
	"time"
)

// Server is the runner side: it serves requests from assistantsd.
type Server struct {
	Home    string // the agent's home, read-write here
	Config  string // the config volume, read-only here
	Scratch string // where the per-process pi agent dirs are made
	// Temp is the scratch of the temporary chats: one directory per
	// chat, with its session file and its uploads. It is meant to be a
	// memory-only volume, so that nothing of such a chat outlives the
	// pod. Empty: this runner starts no temporary chats.
	Temp  string
	PiBin string // "pi"
	Proxy string // URL of the LLM proxy, passed to the extension
	// Grace is how long pi gets to exit after its stdin closed.
	Grace time.Duration

	root     *os.Root
	tempRoot *os.Root // nil without Temp
}

// Serve accepts connections until the listener closes.
func (s *Server) Serve(l net.Listener) error {
	root, err := os.OpenRoot(s.Home)
	if err != nil {
		return err
	}
	s.root = root
	defer root.Close()
	if s.Temp != "" {
		// What is left of the chats of a runner that ran before this one
		// belongs to nobody: their processes are gone.
		if err := s.WipeTemp(); err != nil {
			return err
		}
		if s.tempRoot, err = os.OpenRoot(s.Temp); err != nil {
			return err
		}
		defer s.tempRoot.Close()
	}
	for {
		conn, err := l.Accept()
		if err != nil {
			return err
		}
		go s.handle(conn.(*net.UnixConn))
	}
}

func (s *Server) handle(conn *net.UnixConn) {
	defer conn.Close()
	br := bufio.NewReader(conn)
	line, err := br.ReadBytes('\n')
	if err != nil {
		return
	}
	var req Request
	if err := json.Unmarshal(line, &req); err != nil {
		reply(conn, err)
		return
	}
	if req.Op == "spawn" {
		s.spawn(conn, br, req.Spawn)
		return
	}
	reply(conn, s.fileOp(&req, br))
}

func reply(w io.Writer, err error) {
	r := Reply{OK: err == nil}
	if err != nil {
		r.Error = err.Error()
	}
	line, _ := json.Marshal(r)
	_, _ = w.Write(append(line, '\n'))
}

// place is where a file operation happens: the home, or the scratch
// directory of one temporary chat.
type place struct {
	root *os.Root
	dir  string // the same directory as a path, for the converters
}

// fileOp changes the home on the server's behalf. The server mounts the
// home read-only, so the files keep one owner, the agent, and the server
// holds no write access a planted symlink could abuse.
func (s *Server) fileOp(req *Request, body io.Reader) error {
	switch {
	case req.Op == "temp_wipe":
		return s.WipeTemp()
	case req.Temp != "":
		return s.tempOp(req, body)
	}
	if err := validPath(req.Path); err != nil {
		return err
	}
	home := place{s.root, s.Home}
	switch req.Op {
	case "mkdir":
		return s.root.MkdirAll(req.Path, 0o755)
	case "remove":
		return s.root.RemoveAll(req.Path)
	case "write":
		return home.write(req.Path, io.LimitReader(body, req.Size), req.Size)
	case "rename":
		if err := validPath(req.To); err != nil {
			return err
		}
		if err := s.root.MkdirAll(path.Dir(req.To), 0o755); err != nil {
			return err
		}
		return s.root.Rename(req.Path, req.To)
	case "convert":
		if err := validPath(req.To); err != nil {
			return err
		}
		return home.convert(req.Path, req.To)
	}
	return fmt.Errorf("unknown op %q", req.Op)
}

// tempOp is a file operation in the scratch of a temporary chat: its
// uploads are written and converted there, and the whole directory is
// removed when the chat ends. Nothing else is offered: no rename out of
// the scratch, and no path the server could aim elsewhere.
func (s *Server) tempOp(req *Request, body io.Reader) error {
	if s.tempRoot == nil {
		return errors.New("this runner has no scratch for temporary chats")
	}
	if !idRE.MatchString(req.Temp) {
		return errors.New("bad temporary chat id")
	}
	if req.Op == "temp_remove" {
		return s.tempRoot.RemoveAll(req.Temp)
	}
	if err := validPath(req.Path); err != nil {
		return err
	}
	// 0750 like the home: the agent, and the server through its group.
	if err := s.tempRoot.MkdirAll(req.Temp, 0o750); err != nil {
		return err
	}
	root, err := s.tempRoot.OpenRoot(req.Temp)
	if err != nil {
		return err
	}
	defer root.Close()
	chat := place{root, filepath.Join(s.Temp, req.Temp)}
	switch req.Op {
	case "write":
		return chat.write(req.Path, io.LimitReader(body, req.Size), req.Size)
	case "convert":
		if err := validPath(req.To); err != nil {
			return err
		}
		return chat.convert(req.Path, req.To)
	}
	return fmt.Errorf("unknown op %q for a temporary chat", req.Op)
}

// WipeTemp empties the scratch of the temporary chats: at the runner's
// start, and when a server that starts asks for it. A chat that is
// temporary must not be found again by whoever comes next.
func (s *Server) WipeTemp() error {
	if s.Temp == "" {
		return nil
	}
	// The directory itself stays: it is a mount point.
	if err := os.MkdirAll(s.Temp, 0o750); err != nil {
		return err
	}
	entries, err := os.ReadDir(s.Temp)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if err := os.RemoveAll(filepath.Join(s.Temp, e.Name())); err != nil {
			return err
		}
	}
	return nil
}

// write stores a file through a temporary name, so a reader never sees
// half of an upload or of a memory file.
func (p place) write(name string, body io.Reader, size int64) error {
	if err := p.root.MkdirAll(path.Dir(name), 0o755); err != nil {
		return err
	}
	// A name of its own for every request: two writes to one path at
	// the same time must not share a temporary file.
	tmp := name + ".tmp-" + strconv.FormatUint(rand.Uint64(), 36)
	f, err := p.root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	n, err := io.Copy(f, body)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil && n != size {
		err = fmt.Errorf("short write: %d of %d bytes", n, size)
	}
	if err != nil {
		_ = p.root.Remove(tmp)
		return err
	}
	return p.root.Rename(tmp, name)
}

// convert turns an uploaded document into text the bot can read. The
// parsers (poppler, pandoc) run here, in the container without secrets,
// because a document from outside is exactly what parsers get exploited
// with.
func (p place) convert(from, to string) error {
	if _, err := p.root.Stat(from); err != nil {
		return err
	}
	if err := p.root.MkdirAll(path.Dir(to), 0o755); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	// "./" keeps a file name that starts with a dash from being an option.
	src, dst := "./"+from, "./"+to
	var cmd *exec.Cmd
	switch path.Ext(from) {
	case ".pdf":
		cmd = exec.CommandContext(ctx, "pdftotext", "-layout", src, dst)
	case ".docx", ".odt", ".epub", ".rtf", ".html", ".htm":
		cmd = exec.CommandContext(ctx, "pandoc", "--sandbox", "-t", "plain", "--wrap=none", "-o", dst, src)
	default:
		return fmt.Errorf("no converter for %s", path.Ext(from))
	}
	cmd.Dir = p.dir
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("%s: %v: %s", cmd.Path, err, tail(out, 300))
	}
	return nil
}

func tail(b []byte, n int) string {
	if len(b) > n {
		b = b[len(b)-n:]
	}
	return string(b)
}

// spawn runs one pi and pipes it: bytes from the server go to pi's
// stdin, pi's stdout goes back, and a runner_exit record ends the
// connection.
func (s *Server) spawn(conn *net.UnixConn, in io.Reader, sp *Spawn) {
	if sp == nil {
		reply(conn, errors.New("no spawn data"))
		return
	}
	if err := sp.Validate(); err != nil {
		reply(conn, err)
		return
	}
	agentDir, err := s.agentDir()
	if err != nil {
		reply(conn, err)
		return
	}
	defer os.RemoveAll(agentDir)
	cmd, err := s.command(sp, agentDir)
	if err != nil {
		reply(conn, err)
		return
	}
	stdin, _ := cmd.StdinPipe()
	stderr := &tailBuffer{max: 4000}
	cmd.Stdout, cmd.Stderr = conn, stderr
	if err := cmd.Start(); err != nil {
		reply(conn, err)
		return
	}
	reply(conn, nil)
	log.Printf("runner: pi %d started for bot %s", cmd.Process.Pid, sp.Bot)
	go s.feed(cmd, stdin, in)
	code := 0
	if err := cmd.Wait(); err != nil {
		code = exitCode(err)
	}
	log.Printf("runner: pi %d exited with %d", cmd.Process.Pid, code)
	// Before the exit record: when the server sees it, the scratch
	// directory is already gone.
	os.RemoveAll(agentDir)
	line, _ := json.Marshal(Exit{Type: "runner_exit", Code: code, Stderr: stderr.String()})
	_, _ = conn.Write(append(line, '\n'))
}

// feed copies the server's bytes to pi. When the server closes its side
// (or dies), pi's stdin closes, which pi takes as a request to shut down
// in order; it is killed, with the tools it started, if it has not gone
// after the grace period.
func (s *Server) feed(cmd *exec.Cmd, stdin io.WriteCloser, in io.Reader) {
	_, _ = io.Copy(stdin, in)
	_ = stdin.Close()
	grace := s.Grace
	if grace == 0 {
		grace = 20 * time.Second
	}
	time.AfterFunc(grace, func() {
		// The negative pid addresses the process group: a bash tool's
		// children must not outlive their chat.
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	})
}

func exitCode(err error) int {
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return ee.ExitCode()
	}
	return -1
}

// agentDir makes the pi agent directory of one process. pi needs it
// writable (it takes lock directories next to settings.json and
// auth.json, and writes a model cache), so it cannot be the read-only
// config mount itself. A fresh copy per process means that whatever a
// bot writes there is gone with the process: it cannot reprogram its
// next start.
func (s *Server) agentDir() (string, error) {
	if err := os.MkdirAll(s.Scratch, 0o700); err != nil {
		return "", err
	}
	dir, err := os.MkdirTemp(s.Scratch, "pi-")
	if err != nil {
		return "", err
	}
	for _, name := range []string{"models.json", "settings.json"} {
		data, err := os.ReadFile(filepath.Join(s.Config, "pi", name))
		if err != nil {
			os.RemoveAll(dir)
			return "", err
		}
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
			os.RemoveAll(dir)
			return "", err
		}
	}
	// An empty credential store: the real keys live in the LLM proxy.
	return dir, os.WriteFile(filepath.Join(dir, "auth.json"), []byte("{}\n"), 0o600)
}

// command builds the pi invocation. Resource discovery is off and every
// extension, skill and prompt directory is named by its path on the
// read-only config mount; context files (AGENTS.md) and project files
// are ignored, so nothing a bot writes into its own directory is loaded
// as instructions or code.
func (s *Server) command(sp *Spawn, agentDir string) (*exec.Cmd, error) {
	botDir := filepath.Join(s.Home, "bots", sp.Bot)
	sessions, err := s.sessionDir(sp, botDir)
	if err != nil {
		return nil, err
	}
	ext := filepath.Join(s.Config, "pi", "extensions")
	args := []string{
		"--mode", "rpc", "--agent-dir", agentDir, "--session-dir", sessions,
		"--model", sp.Model, "--no-approve", "--offline",
		"-ne", "-ns", "-np", "-nc", "--no-mcp", "--no-themes",
		"-e", filepath.Join(ext, "assistants.ts"),
		"-e", filepath.Join(ext, "mac-studio-sim", "index.ts"),
		"--prompt-template", filepath.Join(s.Config, "prompts"),
	}
	if sp.SessionFile != "" {
		args = append(args, "--session", filepath.Join(sessions, sp.SessionFile))
	} else {
		args = append(args, "--session-id", sp.SessionID)
	}
	if sp.Thinking != "" {
		args = append(args, "--thinking", sp.Thinking)
	}
	for _, skill := range sp.Skills {
		args = append(args, "--skill", filepath.Join(s.Config, "skills", skill))
	}
	for _, tool := range sp.ExcludeTools {
		args = append(args, "--exclude-tools", tool)
	}
	cmd := exec.Command(s.PiBin, args...)
	cmd.Dir = botDir
	cmd.Env = s.env(sp)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	return cmd, nil
}

// sessionDir is where pi keeps the chat's session file: the bot's
// sessions directory, or for a temporary chat a directory of its own in
// the scratch. The working directory stays the bot's either way: a
// temporary chat is the same bot, with its persona and its memory to
// read.
func (s *Server) sessionDir(sp *Spawn, botDir string) (string, error) {
	dir, mode := filepath.Join(botDir, "sessions"), os.FileMode(0o755)
	if sp.Temp {
		if s.tempRoot == nil {
			return "", errors.New("this runner has no scratch for temporary chats")
		}
		dir, mode = filepath.Join(s.Temp, sp.SessionID, "session"), 0o750
	}
	return dir, os.MkdirAll(dir, mode)
}

// env is pi's whole environment: nothing is inherited, so a variable
// that reaches the runner by mistake does not reach a bot's bash.
func (s *Server) env(sp *Spawn) []string {
	web := "1"
	if !sp.Web {
		web = "0"
	}
	env := []string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + s.Home,
		"LANG=C.UTF-8",
		"TERM=dumb",
		"PI_OFFLINE=1",
		"XDG_RUNTIME_DIR=" + s.Scratch,
		"ASSISTANTS_HOME=" + s.Home,
		"ASSISTANTS_CONFIG=" + s.Config,
		"ASSISTANTS_PROXY=" + s.Proxy,
		"ASSISTANTS_WEB=" + web,
		"ASSISTANTS_BOT_PROFILE=" + filepath.Join(s.Config, "bots", sp.Bot, "bot.json"),
	}
	// Switches of the assistants extension. They decide what the bot is
	// offered, not what it may do: the caps are the proxy's.
	if sp.Images {
		env = append(env, "ASSISTANTS_IMAGES=1")
	}
	if sp.Temp {
		// The extension then refuses to write the bot's memory and tells
		// the model why.
		env = append(env, "ASSISTANTS_TEMPORARY=1")
	}
	if sp.ResearchSources > 0 {
		env = append(env, "ASSISTANTS_RESEARCH_SOURCES="+strconv.Itoa(sp.ResearchSources))
	}
	// The time zone, so the bots tell the user's date and time.
	if tz := os.Getenv("TZ"); tz != "" {
		env = append(env, "TZ="+tz)
	}
	return env
}

// tailBuffer keeps the last max bytes written to it.
type tailBuffer struct {
	mu  sync.Mutex
	max int
	buf []byte
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.buf = append(t.buf, p...)
	if len(t.buf) > t.max {
		t.buf = t.buf[len(t.buf)-t.max:]
	}
	return len(p), nil
}

func (t *tailBuffer) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return string(t.buf)
}
