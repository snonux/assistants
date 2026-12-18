package cli

import (
	"errors"
	"flag"
	"io"
	"os"

	"github.com/snonux/assistants/internal/tui"
)

// runChat opens the chat screen: `assistants` or `assistants chat`.
// Without flags it reopens the bot and chat of the last session.
func runChat(args []string, stderr io.Writer) error {
	fs := flag.NewFlagSet("chat", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var bot, chat string
	fs.StringVar(&bot, "b", "", "bot name or id")
	fs.StringVar(&chat, "c", "", "chat id")
	fs.StringVar(&chat, "chat", "", "same as -c")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if !isTTY(os.Stdin) || !isTTY(os.Stdout) {
		return usagef("the chat screen needs a terminal; use `assistants ask` in scripts")
	}
	cfg, err := loadConfig() // the key set is a setting, not a secret; connect reads the rest again
	if err != nil {
		return err
	}
	c, err := connect()
	if err != nil {
		return err
	}
	if _, err := c.Info(); err != nil { // fail early and with the right exit code
		return err
	}
	if fs.NArg() > 0 {
		return errors.New("unexpected argument: " + fs.Arg(0))
	}
	return tui.Run(tui.Options{
		Backend: tui.NewBackend(c), EditorKeys: cfg.EditorKeys, Bot: bot, Chat: chat, URL: c.URL,
		LoadLast: func() (string, string) { st := loadState(); return st.TUI.Bot, st.TUI.Chat },
		SaveLast: func(bot, chat string) {
			updateState(func(s *lastState) { s.TUI.Bot, s.TUI.Chat = bot, chat })
		},
	})
}
