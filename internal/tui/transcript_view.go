package tui

import (
	"github.com/mattn/go-runewidth"
	"strings"

	"github.com/charmbracelet/x/ansi"
	"sort"
	"strconv"
)

func itoa(n int) string { return strconv.Itoa(n) }

func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// maxToolLines caps the output shown for one tool under Ctrl-O.
const maxToolLines = 30

// renderTranscript draws every item. Finished assistant messages are
// rendered as Markdown once (the renderer caches by text); a message
// still streaming renders its finished blocks as Markdown and shows
// the open block as plain text, because glamour is too slow per token.
func (m *Model) renderTranscript(width int) string {
	items := append(append([]Item(nil), m.earlier...), m.tr.Items...)
	var b strings.Builder
	prev := KindNotice
	for i, it := range items {
		text := m.renderItem(it, width)
		if text == "" {
			continue
		}
		if i > 0 && !(prev == KindTool && it.Kind == KindTool) {
			b.WriteString("\n")
		}
		b.WriteString(text + "\n")
		prev = it.Kind
	}
	return strings.TrimRight(b.String(), "\n")
}

func (m *Model) renderItem(it Item, width int) string {
	switch it.Kind {
	case KindUser:
		return m.renderUser(it, width)
	case KindAssistant:
		return m.renderAssistant(it, width)
	case KindTool:
		return m.renderTool(it, width)
	}
	if it.Key == dividerKey {
		return m.st.dim.Render(divider(it.Text, width))
	}
	return m.st.dim.Render(ansi.Wrap("— "+it.Text, width-1, ""))
}

// divider is a rule with a caption: ──── caption ────.
func divider(caption string, width int) string {
	caption = " " + caption + " "
	side := max(2, (width-runewidth.StringWidth(caption))/2)
	return strings.Repeat("─", side) + caption + strings.Repeat("─", side)
}

func (m *Model) renderUser(it Item, width int) string {
	text := m.st.user.Render("› ") + ansi.Wrap(it.Text, width-3, "")
	text = strings.ReplaceAll(text, "\n", "\n  ")
	var chips []string
	for _, a := range it.Attachments {
		chips = append(chips, m.st.chip.Render("["+a.Name+"]"))
	}
	if len(chips) > 0 {
		text += "\n  " + strings.Join(chips, " ")
	}
	switch it.State {
	case Sending:
		text += m.st.dim.Render("  sending…")
	case Queued:
		text += m.st.dim.Render("  queued")
	case Failed:
		text += m.st.errText.Render("  not sent: " + it.FailMsg)
	}
	return text
}

func (m *Model) renderAssistant(it Item, width int) string {
	var out []string
	if m.showThinking && strings.TrimSpace(it.Thinking) != "" {
		out = append(out, m.st.dim.Render(ansi.Wrap("thinking: "+strings.TrimSpace(it.Thinking), width-1, "")))
	}
	if strings.TrimSpace(it.Text) != "" {
		out = append(out, m.renderMarkdown(it, width))
	}
	if it.Err != "" {
		out = append(out, m.st.errText.Render(ansi.Wrap("error: "+it.Err, width-1, "")))
	}
	return strings.Join(out, "\n")
}

func (m *Model) renderMarkdown(it Item, width int) string {
	if it.Done {
		return m.rend.Render(it.Text)
	}
	done, tail := SplitBlocks(it.Text)
	var parts []string
	for _, blk := range done {
		parts = append(parts, m.rend.Render(blk))
	}
	if strings.TrimSpace(tail) != "" {
		parts = append(parts, ansi.Wrap(tail, width-1, ""))
	}
	return strings.Join(parts, "\n\n")
}

// renderTool is one dim line per call; Ctrl-O adds the output.
func (m *Model) renderTool(it Item, width int) string {
	mark := "·"
	switch {
	case it.IsError:
		mark = "✗"
	case !it.Finished:
		mark = "…"
	}
	line := m.st.dim.Render(truncate("  "+mark+" "+it.Label, width-1))
	if it.IsError {
		line = m.st.errText.Render(truncate("  "+mark+" "+it.Label, width-1))
	}
	if !m.showTools || strings.TrimSpace(it.Output) == "" {
		return line
	}
	lines := strings.Split(strings.TrimRight(it.Output, "\n"), "\n")
	if len(lines) > maxToolLines {
		lines = append(lines[:maxToolLines], "… "+itoa(len(lines)-maxToolLines)+" more lines")
	}
	for i, l := range lines {
		lines[i] = m.st.dim.Render(truncate("    "+l, width-1))
	}
	return line + "\n" + strings.Join(lines, "\n")
}
