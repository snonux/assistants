package tui

import "github.com/charmbracelet/lipgloss"

// styles holds every look the TUI uses. Colours are fixed per light or
// dark background (detected once at start, because asking the terminal
// while the program runs would eat key presses). With NO_COLOR the
// terminal profile is plain, so these styles degrade to bold and faint
// on their own.
type styles struct {
	user, dim, accent, errText, ok lipgloss.Style
	status, chip, sel, rule        lipgloss.Style
}

func newStyles(dark bool) styles {
	pick := func(light, darkC string) lipgloss.Color {
		if dark {
			return lipgloss.Color(darkC)
		}
		return lipgloss.Color(light)
	}
	dim := lipgloss.NewStyle().Foreground(pick("244", "243"))
	return styles{
		user:    lipgloss.NewStyle().Bold(true).Foreground(pick("25", "111")),
		dim:     dim,
		accent:  lipgloss.NewStyle().Foreground(pick("25", "111")),
		errText: lipgloss.NewStyle().Foreground(pick("160", "203")),
		ok:      lipgloss.NewStyle().Foreground(pick("28", "114")),
		status:  lipgloss.NewStyle().Foreground(pick("238", "250")).Background(pick("253", "237")),
		chip:    lipgloss.NewStyle().Foreground(pick("25", "111")),
		sel:     lipgloss.NewStyle().Reverse(true),
		rule:    dim,
	}
}
