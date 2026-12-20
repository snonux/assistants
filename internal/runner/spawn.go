package runner

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"math/rand/v2"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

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
	run, err := s.start(conn, sp)
	if err != nil {
		reply(conn, err)
		return
	}
	send(conn, Reply{OK: true, BotUsers: s.sw.on, UID: run.uid})
	pid := run.cmd.Process.Pid
	log.Printf("runner: pi %d started for bot %s as uid %d", pid, sp.Bot, run.uid)
	go s.feed(run, in)
	code := 0
	if err := run.cmd.Wait(); err != nil {
		code = exitCode(run.cmd, err)
	}
	log.Printf("runner: pi %d exited with %d", pid, code)
	// Before the exit record: when the server sees it, the scratch
	// directory is already gone and nothing of the chat still runs.
	s.ended(run)
	line, _ := json.Marshal(Exit{Type: "runner_exit", Code: code, Stderr: run.stderr.String()})
	_, _ = conn.Write(append(line, '\n'))
}

// running is one pi process.
type running struct {
	bot      string
	uid      int
	cmd      *exec.Cmd
	stdin    io.WriteCloser
	stderr   *tailBuffer
	agentDir string // relative to the scratch
	state    *botState
}

// start makes the directories of one pi and starts it under its bot's
// uid. The bot's lock is held until it runs: see botState.
func (s *Server) start(conn *net.UnixConn, sp *Spawn) (*running, error) {
	uid, err := s.uidOf(sp.Bot, true)
	if err != nil {
		return nil, err
	}
	if err := s.ensureGate(s.root, "bots/"+sp.Bot, uid); err != nil {
		return nil, err
	}
	run := &running{bot: sp.Bot, uid: uid, stderr: &tailBuffer{max: 4000}, state: s.state(sp.Bot)}
	run.state.mu.Lock()
	defer run.state.mu.Unlock()
	scratch, err := s.botScratch(sp.Bot, uid)
	if err != nil {
		return nil, err
	}
	if run.agentDir, err = s.agentDir(sp.Bot, uid); err != nil {
		return nil, err
	}
	if run.cmd, err = s.command(sp, uid, scratch, filepath.Join(s.Scratch, run.agentDir)); err != nil {
		s.removeAgentDir(run)
		return nil, err
	}
	run.stdin, _ = run.cmd.StdinPipe()
	run.cmd.Stdout, run.cmd.Stderr = conn, run.stderr
	if err := run.cmd.Start(); err != nil {
		s.removeAgentDir(run)
		return nil, err
	}
	run.state.live++
	return run, nil
}

// ended clears away what a pi left: the rest of its process group (a
// bash tool's children must not outlive their chat) and its agent
// directory; and when it was the bot's last pi, every process of the
// bot's uid, which also catches what left the group with setsid.
func (s *Server) ended(run *running) {
	run.state.mu.Lock()
	defer run.state.mu.Unlock()
	_ = s.sw.signal(run.uid, -run.cmd.Process.Pid, syscall.SIGKILL)
	if run.state.live--; run.state.live == 0 && s.sw.on {
		_ = s.sw.signal(run.uid, -1, syscall.SIGKILL)
	}
	s.removeAgentDir(run)
}

func (s *Server) removeAgentDir(run *running) {
	if run.agentDir != "" {
		_ = s.sw.as(s.bot(run.uid), func() error { return s.scratchRoot.RemoveAll(run.agentDir) })
	}
}

// feed copies the server's bytes to pi. When the server closes its side
// (or dies), pi's stdin closes, which pi takes as a request to shut down
// in order; it is killed, with the tools it started, if it has not gone
// after the grace period.
func (s *Server) feed(run *running, in io.Reader) {
	_, _ = io.Copy(run.stdin, in)
	_ = run.stdin.Close()
	grace := s.Grace
	if grace == 0 {
		grace = 20 * time.Second
	}
	time.AfterFunc(grace, func() {
		// The negative pid addresses the process group: a bash tool's
		// children must not outlive their chat.
		_ = s.sw.signal(run.uid, -run.cmd.Process.Pid, syscall.SIGKILL)
	})
}

func exitCode(cmd *exec.Cmd, err error) int {
	var ee *exec.ExitError
	switch {
	case errors.As(err, &ee):
		return ee.ExitCode()
	case errors.Is(err, exec.ErrWaitDelay) && cmd.ProcessState != nil:
		// pi ended in order; something it started still held its
		// stderr. That is cleared away next, not pi's failure.
		return cmd.ProcessState.ExitCode()
	}
	return -1
}

// agentDir makes the pi agent directory of one process, in its bot's
// scratch, and returns its path below the scratch. pi needs it
// writable (it takes lock directories next to settings.json and
// auth.json, and writes a model cache), so it cannot be the read-only
// config mount itself. A fresh copy per process means that whatever a
// bot writes there is gone with the process: it cannot reprogram its
// next start.
func (s *Server) agentDir(bot string, uid int) (string, error) {
	files := map[string][]byte{"auth.json": []byte("{}\n")} // the real keys live in the LLM proxy
	for _, name := range []string{"models.json", "settings.json"} {
		data, err := os.ReadFile(filepath.Join(s.Config, "pi", name))
		if err != nil {
			return "", err
		}
		files[name] = data
	}
	dir := bot + "/pi-" + strconv.FormatUint(rand.Uint64(), 36)
	err := s.sw.as(s.bot(uid), func() error {
		if err := s.scratchRoot.Mkdir(dir, 0o700); err != nil {
			return err
		}
		for name, data := range files {
			if err := s.scratchRoot.WriteFile(dir+"/"+name, data, 0o600); err != nil {
				_ = s.scratchRoot.RemoveAll(dir)
				return err
			}
		}
		return nil
	})
	return dir, err
}

// command builds the pi invocation. Resource discovery is off and every
// extension, skill and prompt directory is named by its path on the
// read-only config mount; context files (AGENTS.md) and project files
// are ignored, so nothing a bot writes into its own directory is loaded
// as instructions or code.
func (s *Server) command(sp *Spawn, uid int, scratch, agentDir string) (*exec.Cmd, error) {
	if sp.Temp {
		info, err := os.Stat(filepath.Join(s.Config, "pi", "extensions", tempShellExtension))
		if err != nil || !info.Mode().IsRegular() {
			return nil, errors.New("temporary shell guard is unavailable")
		}
	}
	sessions, err := s.sessionDir(sp, uid)
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(s.PiBin, s.args(sp, agentDir, sessions)...)
	cmd.Dir = s.workingDir(sp)
	cmd.Env = s.env(sp, scratch)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	// A process pi left behind can hold pi's stderr open; without this
	// the wait for pi would last as long as that process does.
	cmd.WaitDelay = time.Second
	if s.sw.on {
		// The bot's uid, its own group and no other: the kernel drops
		// the runner's two capabilities at the exec, and the working
		// directory is entered as the bot.
		cmd.SysProcAttr.Credential = &syscall.Credential{Uid: uint32(uid), Gid: uint32(s.gidOf(uid))}
	}
	return cmd, nil
}

const tempShellExtension = "temporary-shell.ts"

func (s *Server) args(sp *Spawn, agentDir, sessions string) []string {
	ext := filepath.Join(s.Config, "pi", "extensions")
	args := []string{
		"--mode", "rpc", "--agent-dir", agentDir, "--session-dir", sessions,
		"--model", sp.Model, "--no-approve", "--offline",
		"-ne", "-ns", "-np", "-nc", "--no-mcp", "--no-themes",
	}
	if !sp.Group {
		args = append(args, "-e", filepath.Join(ext, "assistants.ts"), "-e", filepath.Join(ext, "mcp.ts"))
	}
	args = append(args, "-e", filepath.Join(ext, "mac-studio-sim", "index.ts"))
	if !sp.Group {
		args = append(args, "--prompt-template", filepath.Join(s.Config, "prompts"))
	}
	if sp.SessionFile != "" {
		args = append(args, "--session", filepath.Join(sessions, sp.SessionFile))
	} else {
		args = append(args, "--session-id", sp.SessionID)
	}
	if sp.Thinking != "" {
		args = append(args, "--thinking", sp.Thinking)
	}
	if sp.Temp {
		args = append(args, "-e", filepath.Join(ext, tempShellExtension))
	}
	if sp.Group {
		return append(args, "--no-tools")
	}
	for _, skill := range sp.Skills {
		dir := filepath.Join(s.Config, "skills", skill)
		if _, err := os.Stat(dir); err != nil {
			// A skill that was deleted, or one the server adds with a
			// tool (browse, vault) on a config without it: the bot runs
			// without it instead of not at all.
			continue
		}
		args = append(args, "--skill", dir)
	}
	excluded := sp.ExcludeTools
	if sp.Temp && !slices.Contains(excluded, "bash") {
		excluded = append(slices.Clone(excluded), "bash")
	}
	if len(excluded) != 0 {
		// Pi reads a comma-separated list. A repeated flag replaces it.
		args = append(args, "--exclude-tools", strings.Join(excluded, ","))
	}
	return args
}

// sessionDir is where pi keeps the chat's session file: the bot's
// sessions directory, or for a temporary chat a directory of its own in
// the scratch, made as the bot's. Temporary work and runtime files
// live beside it so the runner can drop them with the chat.
func (s *Server) sessionDir(sp *Spawn, uid int) (string, error) {
	parent, gate, dir := s.root, "bots/"+sp.Bot, "sessions"
	full := filepath.Join(s.Home, gate, dir)
	if sp.Temp {
		if s.tempRoot == nil {
			return "", errNoTemp
		}
		parent, gate, dir = s.tempRoot, sp.SessionID, "session"
		full = filepath.Join(s.Temp, gate, dir)
	}
	root, err := s.openGate(parent, gate, uid, true)
	if err != nil {
		return "", err
	}
	defer root.Close()
	return full, s.sw.as(s.bot(uid), func() error {
		if sp.Temp {
			for _, name := range []string{"tmp", "run"} {
				if err := root.MkdirAll(name, 0o700); err != nil {
					return err
				}
			}
			if err := root.MkdirAll("workspace", 0o755); err != nil {
				return err
			}
		}
		return root.MkdirAll(dir, 0o755)
	})
}

func (s *Server) workingDir(sp *Spawn) string {
	if sp.Temp {
		return filepath.Join(s.Temp, sp.SessionID, "workspace")
	}
	return filepath.Join(s.Home, "bots", sp.Bot)
}

// env is pi's whole environment: nothing is inherited, so a variable
// that reaches the runner by mistake does not reach a bot's bash.
// HOME is the working directory. Temporary files and sockets for
// temporary chats follow their workspace into the per-chat scratch.
func (s *Server) env(sp *Spawn, scratch string) []string {
	web := "1"
	if !sp.Web {
		web = "0"
	}
	if sp.Temp {
		scratch = filepath.Join(s.Temp, sp.SessionID)
	}
	env := []string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + s.workingDir(sp),
		"TMPDIR=" + filepath.Join(scratch, "tmp"),
		"XDG_RUNTIME_DIR=" + filepath.Join(scratch, "run"),
		"LANG=C.UTF-8",
		"TERM=dumb",
		"PI_OFFLINE=1",
		"ASSISTANTS_HOME=" + s.Home,
		"ASSISTANTS_CONFIG=" + s.Config,
		"ASSISTANTS_PROXY=" + s.Proxy,
		"ASSISTANTS_WEB=" + web,
		"ASSISTANTS_BOT_PROFILE=" + filepath.Join(s.Config, "bots", sp.Bot, "bot.json"),
	}
	if sp.Temp {
		env = append(env, "ASSISTANTS_TEMP_CHAT="+sp.SessionID,
			"ASSISTANTS_BOT_HOME="+filepath.Join(s.Home, "bots", sp.Bot))
	}
	// The time zone, so the bots tell the user's date and time.
	if tz := os.Getenv("TZ"); tz != "" {
		env = append(env, "TZ="+tz)
	}
	return append(env, switches(sp)...)
}

// switches are the variables of the assistants extension. They decide
// what the bot is offered, not what it may do: the caps are the proxy's.
func switches(sp *Spawn) []string {
	var env []string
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
	if sp.Ticket != "" {
		// What the calls to the server's tool routes carry: it says
		// which chat, and so which bot, is asking. No other bot can
		// read it here: the environment of a process is its user's.
		env = append(env, "ASSISTANTS_TICKET="+sp.Ticket)
		if slices.Contains(sp.Skills, "mail-send") {
			env = append(env, "ASSISTANTS_MAIL_SEND=1")
		}
		if slices.Contains(sp.Skills, "mail") {
			env = append(env, "ASSISTANTS_MAIL=1")
		}
		if slices.Contains(sp.Skills, "oura") {
			env = append(env, "ASSISTANTS_OURA=1")
		}
	}
	if sp.Browser && sp.Ticket != "" {
		// The browser tool. The browser itself is in another pod behind
		// the server; nothing here says where, and no token of it comes
		// this way.
		env = append(env, "ASSISTANTS_BROWSER=1")
		if sp.Vault {
			env = append(env, "ASSISTANTS_VAULT=1")
		}
	}
	return env
}
