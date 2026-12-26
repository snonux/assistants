package tui

import (
	"errors"
	"fmt"
	"os"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// ErrSwitchServer asks the caller to reopen chat on the other server.
var ErrSwitchServer = errors.New("switch server")

// Run starts the chat screen and returns when the user quits.
func Run(opts Options) error {
	// Detecting the background asks the terminal, which must happen
	// before Bubble Tea takes over the input.
	opts.Dark = lipgloss.HasDarkBackground()
	if opts.Editor == "" {
		// $VISUAL is the full-screen editor by convention; $EDITOR the fallback.
		opts.Editor = os.Getenv("VISUAL")
		if opts.Editor == "" {
			opts.Editor = os.Getenv("EDITOR")
		}
	}
	if opts.Out == nil {
		opts.Out = os.Stdout
	}
	// The mouse stays off so the terminal's own text selection works.
	p := tea.NewProgram(New(opts), tea.WithAltScreen(), tea.WithReportFocus())
	final, err := p.Run()
	if m, ok := final.(*Model); ok {
		m.stopShell(textShellLeft)
		m.leaveDirect()
		m.revokeWorkspace()
	}
	if err != nil {
		return fmt.Errorf("terminal: %w", err)
	}
	if m, ok := final.(*Model); ok && m.switchServer {
		return ErrSwitchServer
	}
	if m, ok := final.(*Model); ok && m.quitNote != "" {
		fmt.Fprint(opts.Out, m.quitNote) // /logout: what was forgotten, and what still signs in
	}
	if m, ok := final.(*Model); ok && m.quitErr != nil {
		// Said after the screen is gone: the promise of the quit question
		// was not kept, and the user should know what is left.
		return fmt.Errorf("the temporary chat could not be ended on the server (it ends by itself when nothing is said in it): %s", errText(m.quitErr))
	}
	return nil
}
