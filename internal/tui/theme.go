package tui

import (
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/muesli/termenv"

	"github.com/snonux/assistants/internal/themes"
)

// The themes of the terminal client are the ones of the web UI and the
// Android app (internal/themes, from testdata/themes.json). The choice
// is this machine's (theme in config.toml), not the account's: what
// suits a browser says nothing about a terminal.
//
// "system" with the two default themes is the look from before there
// were themes: the terminal's own background and a handful of colours
// from its palette. Any other choice paints the whole screen: every
// row gets the theme's background and text colour, and the styles
// take the theme's roles. The colours are given as true colour; on a
// terminal with 256 colours (or 16) they come out as the nearest one,
// and with NO_COLOR nothing is painted at all.

// themeStyles are the looks of a theme, from its roles.
func themeStyles(t themes.Theme) styles {
	c := func(hex string) lipgloss.Color { return lipgloss.Color(hex) }
	col := t.Colors
	dim := lipgloss.NewStyle().Foreground(c(col.Muted))
	return styles{
		user:    lipgloss.NewStyle().Bold(true).Foreground(c(col.Accent)),
		dim:     dim,
		accent:  lipgloss.NewStyle().Foreground(c(col.Accent)),
		errText: lipgloss.NewStyle().Foreground(c(col.Danger)),
		ok:      lipgloss.NewStyle().Foreground(c(col.Success)),
		status:  lipgloss.NewStyle().Foreground(c(col.Text)).Background(c(col.Raised)),
		chip:    lipgloss.NewStyle().Foreground(c(col.Link)),
		sel:     lipgloss.NewStyle().Foreground(c(col.AccentText)).Background(c(col.Accent)),
		rule:    lipgloss.NewStyle().Foreground(c(col.Border)),
	}
}

// baseSGR is the escape sequence that sets a theme's text colour and
// background, in what the terminal can show: true colour, the nearest
// of 256 or of 16. "" where it shows no colour (NO_COLOR, a pipe).
func baseSGR(t themes.Theme, p termenv.Profile) (fg, bg string) {
	f, b := p.Color(t.Colors.Text), p.Color(t.Colors.Background)
	if f == nil || b == nil || f.Sequence(false) == "" || b.Sequence(true) == "" {
		return "", ""
	}
	return "\x1b[" + f.Sequence(false) + "m", "\x1b[" + b.Sequence(true) + "m"
}

// paint gives every row of the screen the theme's background and text
// colour. The styles inside a row end with a reset, which would put
// the terminal's own colours back for the rest of the row: after each
// reset the base is set again. Rows are filled to the width, so the
// background has no holes.
func paint(view, fg, bg string, width, height int) string {
	if fg == "" || bg == "" {
		return view
	}
	base := fg + bg
	again := strings.NewReplacer("\x1b[0m", "\x1b[0m"+base, "\x1b[m", "\x1b[m"+base, "\x1b[39m", fg, "\x1b[49m", bg)
	rows := strings.Split(view, "\n")
	for len(rows) < height {
		rows = append(rows, "")
	}
	for i, row := range rows {
		pad := max(0, width-ansi.StringWidth(row))
		rows[i] = base + again.Replace(row) + strings.Repeat(" ", pad) + "\x1b[0m"
	}
	return strings.Join(rows, "\n")
}

// themeChoice is the choice in force.
func (m *Model) themeChoice() themes.Choice {
	return themes.Choice{Theme: m.opts.Theme, Light: m.opts.ThemeLight, Dark: m.opts.ThemeDark}.Normal()
}

// applyTheme puts a choice on screen (and keeps it in the options):
// the styles, the colours of the message box, the Markdown style, the
// base colours of the rows.
func (m *Model) applyTheme(c themes.Choice) {
	c = c.Normal()
	m.opts.Theme, m.opts.ThemeLight, m.opts.ThemeDark = c.Theme, c.Light, c.Dark
	if c.Plain() {
		m.opts.Dark, m.paintFg, m.paintBg = m.termDark, "", ""
		m.st = newStyles(m.termDark)
	} else {
		t := c.Resolve(m.termDark)
		m.opts.Dark = t.Base == "dark" // the Markdown style follows the theme, not the terminal
		m.paintFg, m.paintBg = baseSGR(t, lipgloss.ColorProfile())
		m.st = themeStyles(t)
	}
	m.ta.FocusedStyle.Prompt, m.ta.FocusedStyle.Placeholder = m.st.accent, m.st.dim
	m.rend = nil // rendered Markdown carries the old colours
	if m.width > 0 {
		m.layout()
	}
}

// themeCommand is /theme: a name sets the theme, "system" follows the
// terminal's background ("system <light> <dark>" says with which two
// themes), and no word opens the list.
func (m *Model) themeCommand(arg string) tea.Cmd {
	if arg == "" {
		m.pickTheme()
		return nil
	}
	choice, err := themes.Parse(arg, m.themeChoice())
	if err != nil {
		return m.setNotify(capital(err.Error()), 2*noticeTime)
	}
	return m.setTheme(choice)
}

// setTheme applies a choice and keeps it for the next run.
func (m *Model) setTheme(c themes.Choice) tea.Cmd {
	m.applyTheme(c)
	note := "theme: " + c.Label()
	if m.opts.SaveTheme != nil {
		if err := m.opts.SaveTheme(c.Theme, c.Light, c.Dark); err != nil {
			note += " (for this run only: " + errText(err) + ")"
		}
	}
	if !c.Plain() && m.paintBg == "" {
		note += " · this terminal shows no colours (NO_COLOR)"
	}
	return m.setNotify(note, noticeTime)
}

// Values of the list's two rows that choose what "system" uses.
const (
	pickSystemLight = "+light"
	pickSystemDark  = "+dark"
)

// themeItems is the list: "System", every theme, and the two rows
// that choose the themes of "System".
func themeItems(now themes.Choice) []pickItem {
	light, _ := themes.Find(now.Light)
	dark, _ := themes.Find(now.Dark)
	items := []pickItem{{label: "System", desc: light.Label + " on a light terminal, " + dark.Label + " on a dark one", value: themes.System, mark: now.Theme == themes.System}}
	for _, t := range themes.All {
		items = append(items, pickItem{label: t.Label, desc: t.Base, value: t.Name, mark: now.Theme == t.Name})
	}
	return append(items,
		pickItem{label: "Light theme for System…", desc: light.Label, value: pickSystemLight},
		pickItem{label: "Dark theme for System…", desc: dark.Label, value: pickSystemDark})
}

// pickTheme is the list with a preview: the theme under the cursor is
// on screen while moving through the list, Enter keeps it, and Esc
// puts back the one that was there.
func (m *Model) pickTheme() {
	now := m.themeChoice()
	items := themeItems(now)
	sel := 0
	for i, it := range items {
		if it.mark {
			sel = i
		}
	}
	m.openPicker(&picker{title: "Theme", items: items, sel: sel, hint: "↑/↓ try a theme on · Enter keeps it · Esc leaves things as they were",
		onMove: func(it pickItem) {
			if it.value != pickSystemLight && it.value != pickSystemDark {
				m.applyTheme(themes.Choice{Theme: it.value, Light: now.Light, Dark: now.Dark})
			}
		},
		onEsc: func() tea.Cmd { m.applyTheme(now); return nil },
		onPick: func(it pickItem) tea.Cmd {
			m.closeOverlay()
			switch it.value {
			case pickSystemLight:
				m.pickSystemTheme(now, "light")
				return nil
			case pickSystemDark:
				m.pickSystemTheme(now, "dark")
				return nil
			}
			return m.setTheme(themes.Choice{Theme: it.value, Light: now.Light, Dark: now.Dark})
		}})
}

// pickSystemTheme chooses the light or the dark theme of "System". The
// preview shows that theme itself, whatever the terminal is.
func (m *Model) pickSystemTheme(now themes.Choice, base string) {
	var items []pickItem
	sel := 0
	for _, t := range themes.All {
		if t.Base != base {
			continue
		}
		if t.Name == now.Light || t.Name == now.Dark {
			sel = len(items)
		}
		items = append(items, pickItem{label: t.Label, value: t.Name, mark: t.Name == now.Light || t.Name == now.Dark})
	}
	m.openPicker(&picker{title: capital(base) + " theme for System", items: items, sel: sel, hint: "↑/↓ try a theme on · Enter keeps it · Esc",
		onMove: func(it pickItem) { m.applyTheme(themes.Choice{Theme: it.value, Light: now.Light, Dark: now.Dark}) },
		onEsc:  func() tea.Cmd { m.applyTheme(now); return nil },
		onPick: func(it pickItem) tea.Cmd {
			m.closeOverlay()
			next := now
			if base == "light" {
				next.Light = it.value
			} else {
				next.Dark = it.value
			}
			return m.setTheme(next)
		}})
}
