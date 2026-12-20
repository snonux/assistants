package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"golang.org/x/term"

	"git.buetow.org/assistants/internal/client"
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

func directLine(t *term.Terminal) (string, error) {
	fd := int(os.Stdin.Fd())
	state, err := term.MakeRaw(fd)
	if err != nil {
		return "", err
	}
	defer term.Restore(fd, state)
	if w, h, err := term.GetSize(fd); err == nil {
		_ = t.SetSize(w, h)
	}
	t.SetBracketedPasteMode(true)
	defer t.SetBracketedPasteMode(false)
	return t.ReadLine()
}

// A direct session is independent of the server chat. Nothing queued,
// pasted as a command, or already in a server transcript is replayed.
func directChat(bot, model string) error {
	s, err := newDirect(bot, model)
	if err != nil {
		return err
	}
	fmt.Printf("Direct mode · OpenRouter · %s · %s\n", client.Printable(s.bot.Name), s.model)
	fmt.Println("No server tools or spending limits. Chat stays in memory until /quit. /new clears it.")
	if s.bot.ID != "" {
		fmt.Println("/sync saves completed turns to a new server chat when connected.")
	}
	t := term.NewTerminal(struct {
		io.Reader
		io.Writer
	}{os.Stdin, os.Stdout}, "› ")
	for {
		line, err := directLine(t)
		if errors.Is(err, io.EOF) {
			fmt.Println()
			return nil
		}
		pasted := errors.Is(err, term.ErrPasteIndicator)
		if err != nil && !pasted {
			return err
		}
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if !pasted && strings.HasPrefix(line, "/") {
			if line == "/quit" || line == "/exit" {
				return nil
			}
			s.command(line)
			continue
		}
		w := directOutput(os.Stdout, false)
		w.activity = terminalActivity(os.Stdout, false)
		if err = s.answer(line, 0, w); err != nil {
			fmt.Fprintln(os.Stderr, client.Printable(err.Error()))
		}
	}
}

func (s *directSession) command(line string) {
	switch line {
	case "/new":
		s.turns = nil
		s.synced = 0
		s.chat, s.base = "", ""
		fmt.Println("New direct chat.")
	case "/sync":
		if err := s.sync(); err != nil {
			fmt.Fprintln(os.Stderr, client.Printable(err.Error()))
		} else {
			fmt.Println("Saved to server chat", client.Printable(s.chat))
		}
	default:
		fmt.Println("Direct mode commands: /new, /sync, /quit")
	}
}

// Only the user's /sync command contacts the server. Keep each turn's
// original ID so a lost acknowledgement cannot duplicate the prompt.
func (s *directSession) sync() error {
	if s.bot.ID == "" {
		return errors.New("start with -b and a cached bot to enable /sync")
	}
	if len(s.turns) == 0 {
		return errors.New("no completed turns")
	}
	c, err := connect()
	if err != nil {
		return err
	}
	if c.URL != s.server {
		return errors.New("server changed during this session")
	}
	for s.synced < len(s.turns) {
		x := s.turns[s.synced]
		x.Chat, x.Base = s.chat, s.base
		ack, err := c.Import(s.bot.ID, x)
		if err != nil {
			return err
		}
		if ack.Chat == "" || ack.Revision != x.ID {
			return errors.New("server did not confirm the import")
		}
		s.chat, s.base = ack.Chat, ack.Revision
		s.synced++
	}
	return nil
}

func offerDirectOnFailure(bot string, cause error, configFailed bool) error {
	var api *client.Error
	if !(configFailed || errors.Is(cause, errNotSignedIn) || exitCode(cause) == exitUnreachable || exitCode(cause) == exitTimeout ||
		(errors.As(cause, &api) && api.Status >= 500)) {
		return cause
	}
	fmt.Fprintln(os.Stderr, "Assistants unavailable. Direct mode uses OpenRouter without server tools or spending limits.")
	choice, err := newPrompter(os.Stdin, os.Stderr).line("Start a new direct chat? [y/N]", "")
	if err != nil || !strings.EqualFold(choice, "y") {
		return cause
	}
	return directChat(bot, "")
}

const serverProbeTimeout = 8 * time.Second
