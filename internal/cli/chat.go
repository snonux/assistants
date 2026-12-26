package cli

import (
	"errors"
	"flag"
	"io"
	"os"
	"strings"

	"git.buetow.org/assistants/internal/client"
	"git.buetow.org/assistants/internal/tui"
)

// runChat opens the chat screen: `assistants` or `assistants chat`.
// Without flags it reopens the bot and chat of the last session.
func runChat(args []string, stderr io.Writer) error {
	fs := flag.NewFlagSet("chat", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var bot, chat, model string
	dir := fs.String("workspace", "", "offer local project files to this chat")
	withoutServer := fs.Bool("direct", false, "open a separate OpenRouter conversation without the server")
	fs.StringVar(&model, "m", "", "OpenRouter model for --direct")
	fs.StringVar(&bot, "b", "", "bot name or id")
	fs.StringVar(&chat, "c", "", "chat id")
	fs.StringVar(&chat, "chat", "", "same as -c")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if !isTTY(os.Stdin) || !isTTY(os.Stdout) {
		return usagef("the chat screen needs a terminal; use `assistants ask` in scripts")
	}
	if fs.NArg() > 0 {
		return errors.New("unexpected argument: " + fs.Arg(0))
	}
	if *withoutServer {
		if chat != "" {
			return usagef("Direct mode starts a separate chat. Omit -c.")
		}
		return directChat(bot, model, *dir)
	}
	if model != "" {
		return usagef("chat -m requires --direct")
	}
	for {
		cfg, err := readConfigFile()
		if err != nil {
			return err
		}
		next, _ := otherBackend(cfg)
		err = openServerChat(cfg, *dir, bot, chat)
		if !errors.Is(err, tui.ErrSwitchServer) {
			return err
		}
		if err := runBackend([]string{next}, stderr); err != nil {
			return err
		}
		// Never carry a chat id or local workspace permission across servers.
		bot, chat, *dir = "", "", ""
	}
}

func openServerChat(cfg Config, dir, bot, chat string) error {
	c, err := connect()
	if err != nil {
		return offerDirectOnFailure(bot, err, true)
	}
	c.OnConflict = nil // The full-screen client draws its own persistent warning.
	direct, err := directOptions(cfg, c.URL)
	if err != nil {
		return err
	}
	if err := probeServer(c); err != nil && !(serverDown(err) && openOffline(direct, c.URL)) {
		if name, dest := otherBackend(cfg); name != "" {
			answer, _ := newPrompter(os.Stdin, os.Stderr).line("Switch to "+name+" "+client.Printable(dest)+"? [y/N]", "")
			if saidYes(answer) {
				return tui.ErrSwitchServer
			}
		}
		return offerDirectOnFailure(bot, err, false)
	}
	return tui.Run(chatOptions(cfg, c, direct, dir, bot, chat))
}

// probeServer finds out quickly whether the server answers.
func probeServer(c *client.Client) error {
	original := c.HTTP.Timeout
	c.HTTP.Timeout = serverProbeTimeout
	defer func() { c.HTTP.Timeout = original }()
	_, err := c.Info()
	return err
}

func chatOptions(cfg Config, c *client.Client, direct *tui.DirectOptions, dir, bot, chat string) tui.Options {
	_, other := otherBackend(cfg)
	state := stateFor(cfg, c.URL)
	return tui.Options{OtherServer: other,
		Workspace: dir, Direct: direct, Backend: tui.NewBackend(c), EditorKeys: cfg.EditorKeys, Theme: cfg.Theme, ThemeLight: cfg.ThemeLight, ThemeDark: cfg.ThemeDark,
		SaveTheme: saveTheme, SignOut: signOut, SpeakCommand: cfg.SpeakCommand, Bot: bot, Chat: chat, URL: c.URL,
		LoadLast: func() (string, string) { st := state.load(); return st.TUI.Bot, st.TUI.Chat },
		SaveLast: func(bot, chat string) {
			state.update(func(s *lastState) { s.TUI.Bot, s.TUI.Chat = bot, chat })
		},
		SignIn:    func(password string) (string, error) { return signInAgain(c, password) },
		LoadDraft: func(key string) string { return state.load().Drafts[key] },
		SaveDraft: state.saveDraft,
		// NO_COLOR asks for plain output; a dumb terminal would print the
		// link sequences as text.
		Links: os.Getenv("NO_COLOR") == "" && os.Getenv("TERM") != "dumb",
	}
}

// signOut is /logout in the chat screen: `assistants logout`, with its
// words kept for after the screen is gone.
func signOut() (string, error) {
	var said strings.Builder
	err := runLogout(&said)
	return said.String(), err
}

// signInAgain checks a password typed in the chat screen after the
// server refused the stored one, and makes the running client use it.
// The login route is asked because its refusal carries the server's
// own words; a server without that answer is asked for /api/info.
func signInAgain(c *client.Client, password string) (string, error) {
	probe := client.New(c.URL, password)
	probe.BasicUser, probe.BasicPass = c.BasicUser, c.BasicPass
	if err := probe.Login(); err != nil {
		if client.IsAuth(err) {
			return "", err
		}
		if _, err := probe.Info(); err != nil {
			return "", err
		}
	}
	c.SetToken(password)
	wrote, err := savePassword(password)
	switch {
	case err != nil:
		return "The password could not be saved: " + err.Error(), nil
	case !wrote:
		return "Not saved: the config file uses password_cmd.", nil
	}
	return "", nil
}

// maxDrafts bounds the state file: drafts of chats that were deleted
// elsewhere would otherwise stay for ever.
const maxDrafts = 100

// saveDraft keeps (or, for an empty text, forgets) one chat's unsent
// text. When there are too many, the whole map is dropped but for this
// one: losing old drafts is better than a file that only grows.
func saveDraft(key, text string) {
	currentState().saveDraft(key, text)
}

func (state statePath) saveDraft(key, text string) {
	state.update(func(s *lastState) {
		if text == "" {
			delete(s.Drafts, key)
			return
		}
		if s.Drafts == nil || len(s.Drafts) >= maxDrafts {
			s.Drafts = map[string]string{}
		}
		s.Drafts[key] = text
	})
}
