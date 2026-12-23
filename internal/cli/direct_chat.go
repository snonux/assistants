package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"time"

	"git.buetow.org/assistants/internal/client"
	"git.buetow.org/assistants/internal/tui"
	"git.buetow.org/assistants/internal/workspace"
)

func runDirect(args []string, out, stderr io.Writer) error {
	if len(args) == 1 {
		switch args[0] {
		case "refresh":
			return refreshDirect(out)
		case "bots":
			cfg, err := readConfigFile()
			if err != nil {
				return err
			}
			list, err := directBots(directServer(cfg))
			if err != nil {
				return err
			}
			for _, b := range list {
				fmt.Fprintln(out, client.Printable(b.Name))
			}
			return nil
		}
	}
	return runChat(append([]string{"--direct"}, args...), stderr)
}

// A direct session is independent of the server chat. Nothing queued,
// pasted as a command, or already in a server transcript is replayed.
func directChat(bot, model, dir string) error {
	s, err := newDirect(bot, model)
	if err != nil {
		return err
	}
	fmt.Printf("Direct mode · OpenRouter · %s · %s\n", client.Printable(s.bot.Name), s.model)
	fmt.Println("The bot can search and read the web. No server tools or spending limits. Chat stays in memory until /quit. /new clears it.")
	if s.bot.ID != "" {
		fmt.Println("/sync saves completed turns to a new server chat when connected.")
	} else {
		fmt.Println("/sync <bot> saves completed turns to a new chat of that server bot when connected.")
	}
	defer func() { s.files.Close() }()
	s.read = newDirectInput(os.Stdin, os.Stdout).next
	if dir != "" {
		s.workspace(dir)
	}
	return s.converse(s.send)
}

// converse runs the chat until the user leaves. s.read returns a message
// and whether it was pasted, which keeps it from being a command.
func (s *directSession) converse(send func(string)) error {
	warned := false
	for {
		line, pasted, err := s.read(s.prompt())
		if err != nil && !errors.Is(err, io.EOF) {
			return err
		}
		line = strings.TrimSpace(line)
		if err != nil || !pasted && (line == "/quit" || line == "/exit") {
			unsaved := len(s.turns) - s.synced
			if warned || unsaved == 0 {
				return nil
			}
			// The second request in a row leaves, so this cannot trap
			// anybody, not even an input that has really ended.
			warned = true
			fmt.Printf("Not saved: %d turn(s). /sync saves them. To discard them, repeat Ctrl-C, Ctrl-D or /quit.\n", unsaved)
			continue
		}
		warned = false
		switch {
		case line == "":
		case strings.HasPrefix(line, "!") && pasted:
			fmt.Println("Type a shell command directly to run it.")
		case strings.HasPrefix(line, "!"):
			s.shell(line)
		case pasted || !strings.HasPrefix(line, "/"):
			send(line)
		default:
			s.command(line)
		}
	}
}

func (s *directSession) prompt() string {
	if s.files != nil {
		return "Laptop " + client.Printable(s.files.Name()) + " › "
	}
	return "› "
}

// send asks the model and prints the answer or why there is none.
func (s *directSession) send(prompt string) {
	w := directOutput(os.Stdout, false)
	w.activity = terminalActivity(os.Stdout, false)
	if err := s.answer(prompt, 0, w); err != nil {
		fmt.Fprintln(os.Stderr, client.Printable(err.Error()))
	}
}

func (s *directSession) command(line string) {
	switch cmd, arg, _ := strings.Cut(line, " "); cmd {
	case "/lcd":
		fmt.Println(s.localDir.Change(arg, s.files))
		return
	case "/workspace":
		s.workspace(strings.TrimSpace(arg))
		return
	case "/sync":
		if err := s.interruptibleSync(strings.TrimSpace(arg), os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, client.Printable(err.Error()))
		} else {
			fmt.Println("Saved to server chat", client.Printable(s.chat))
		}
		return
	}
	switch line {
	case "/new":
		s.files.Close()
		s.files = nil
		s.turns = nil
		s.synced = 0
		s.chat, s.base, s.shellChat = "", "", ""
		s.expected, s.missing = "", false
		fmt.Println("New direct chat.")
	default:
		fmt.Println("Direct mode commands: !command (server with -b), !!command (local shell), /lcd [path|-], /workspace [path|status|off], /new, /sync [bot|merge|branch|new], /quit")
	}
}

// serverDown: nobody answered, or a proxy in front of the server did.
func serverDown(err error) bool {
	var api *client.Error
	return exitCode(err) == exitUnreachable || exitCode(err) == exitTimeout || errors.As(err, &api) && api.Status >= 500
}

// offerDirectOnFailure asks before a chat without the server begins. It is
// for those who have not set Direct mode up, or have no server or no known
// bots yet: for the others the chat screen opens as usual (openOffline).
func offerDirectOnFailure(bot string, cause error, configFailed bool) error {
	if !configFailed && !errors.Is(cause, errNotSignedIn) && !serverDown(cause) {
		return cause
	}
	fmt.Fprintln(os.Stderr, "Assistants unavailable. Direct mode uses OpenRouter, without the server's tools or spending limits.")
	choice, err := newPrompter(os.Stdin, os.Stderr).line("Start a new direct chat? [y/N]", "")
	if err != nil || !saidYes(strings.TrimSpace(choice)) {
		return cause
	}
	return directChat(bot, "", "")
}

const serverProbeTimeout = 8 * time.Second

func (s *directSession) workspace(arg string) {
	switch arg {
	case "", "status":
		fmt.Println("Laptop workspace ·", client.Printable(s.files.Name()))
		return
	case "off":
		s.files.Close()
		s.files = nil
		fmt.Println("Laptop workspace off")
		return
	}
	dir, err := workspace.Resolve(s.localDir.Path(arg))
	if err != nil {
		fmt.Fprintln(os.Stderr, client.Printable(err.Error()))
		return
	}
	fmt.Println("Laptop workspace ·", client.Printable(dir))
	fmt.Println(workspace.Warning)
	// Through the chat's own input: there Ctrl-C is an answer (no). Read
	// from the terminal directly it would end the process and the chat.
	choice, _, err := s.read("Enable? [y/N] ")
	if err != nil || !saidYes(strings.TrimSpace(choice)) {
		// Say what holds now: an earlier folder stays open after a no.
		fmt.Println("Not changed. Laptop workspace ·", client.Printable(s.files.Name()))
		return
	}
	files, err := workspace.Open(dir)
	if err != nil {
		fmt.Fprintln(os.Stderr, client.Printable(err.Error()))
		return
	}
	s.files.Close()
	s.files = files
}

func (s *directSession) shell(line string) {
	cmd, local := strings.CutPrefix(line, "!!")
	if !local {
		cmd = line[1:]
	}
	if strings.TrimSpace(cmd) == "" || strings.ContainsAny(cmd, "\r\n") {
		fmt.Println("Enter one shell command")
		return
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, 95*time.Second)
	defer cancel()
	dir := s.localDir.ShellDir(s.files)
	a := terminalActivity(os.Stdout, false)
	var result client.ShellResult
	var err error
	if local {
		a.show("Running on laptop…")
		result, err = tui.LocalShell(ctx, dir, cmd)
	} else {
		a.show("Running on server…")
		result, err = s.serverShell(ctx, cmd)
	}
	a.clear()
	fmt.Println(tui.ShellText(result, err))
}

// An explicit ! command has its own server chat. Sharing /sync's chat
// would change its revision behind the importer's back.
func (s *directSession) serverShell(ctx context.Context, command string) (client.ShellResult, error) {
	var empty client.ShellResult
	if s.bot.ID == "" {
		return empty, errors.New("server commands require a cached bot selected with -b")
	}
	c, err := connect()
	if err != nil {
		return empty, err
	}
	if c.URL != s.server {
		return empty, errors.New("server changed during this session")
	}
	if s.shellChat == "" {
		chat, err := c.CreateChat(s.bot.ID)
		if err != nil {
			return empty, err
		}
		s.shellChat = chat.ID
	}
	return c.UserShell(ctx, s.bot.ID, s.shellChat, "", command)
}
