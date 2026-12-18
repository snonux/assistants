package tui

import (
	"fmt"
	"os"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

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
	p := tea.NewProgram(New(opts), tea.WithAltScreen())
	_, err := p.Run()
	if err != nil {
		return fmt.Errorf("terminal: %w", err)
	}
	return nil
}
