package tui

import (
	"encoding/json"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/mattn/go-runewidth"

	"git.buetow.org/assistants/internal/client"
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
	text := m.renderItems(m.allItems(), -1, width)
	if m.unanswered() != nil {
		text = strings.TrimLeft(text+"\n\n", "\n") + m.st.dim.Render(ansi.Wrap("— "+textNoAnswer+"Press r to ask again.", width-1, ""))
	}
	return text
}

// allItems is everything on screen: what a "start fresh" kept above
// the divider, then the open chat.
func (m *Model) allItems() []Item {
	return append(append([]Item(nil), m.earlier...), m.tr.Items...)
}

// lineOfItem is the screen line at which item i begins.
func (m *Model) lineOfItem(i int) int {
	if i <= 0 {
		return 0
	}
	return strings.Count(m.renderItems(m.allItems(), i, m.vp.Width), "\n") + 2 // the blank line between items
}

// renderItems draws the first upto items (all of them for -1). The
// line under an answer needs the items after it too, so the whole list
// is passed either way.
func (m *Model) renderItems(items []Item, upto, width int) string {
	var b strings.Builder
	prev := KindNotice
	marked, edited := m.selectedItem(), -1
	if e := m.editedItem(); e >= 0 && m.mode != modeSelect {
		edited = len(m.earlier) + e
		marked = edited
	}
	run := m.runBegins(items)
	for i, it := range items {
		if upto >= 0 && i >= upto {
			break
		}
		note := ""
		if i >= run {
			it, note = unfoldNote(it, width)
		}
		text := m.renderItem(it, width)
		if note != "" {
			text += "\n" + m.st.dim.Render(note)
		}
		// The live transcript begins after the earlier items; only it
		// can still be running.
		if meta := answerMeta(items, i, m.tr.Running && i >= len(m.earlier), m.models); meta != "" {
			// Under the answer; alone when the item itself draws nothing.
			text = strings.TrimLeft(strings.TrimRight(text, "\n")+"\n"+m.st.dim.Render(truncate("  "+meta, width-1)), "\n")
		}
		if answerEnd(items, i, m.tr.Running && i >= len(m.earlier)) {
			// The files the answer wrote, one chip a line (filechips.go).
			for _, f := range answerFiles(items, i) {
				text = strings.TrimLeft(strings.TrimRight(text, "\n")+"\n"+m.st.dim.Render(truncate("  "+fileChip(f, m.botID), width-1)), "\n")
			}
		}
		if i == marked && text != "" {
			// Ctrl-X, Alt-E: a bar down the side of what is chosen.
			text = m.st.accent.Render("▌") + strings.ReplaceAll(text, "\n", "\n"+m.st.accent.Render("▌"))
		}
		if edited >= 0 && i > edited {
			text = m.afterEdit(text)
		}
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
	if it.Key == directKey {
		// A line across the chat where it leaves the server, and what
		// that means in small print under it.
		return m.st.dim.Render(divider(directMark, width) + "\n" + ansi.Wrap(it.Text, width-1, ""))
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
		text += m.st.dim.Render("  " + textSending)
	case Queued:
		text += m.st.dim.Render("  " + map[bool]string{false: textQueued, true: textQueuedLater}[it.FollowUp])
	case Failed:
		// The text stays in the bubble: nothing typed is lost, and r
		// sends it again.
		why := it.FailMsg
		if why == "" {
			why = textNotSent
		}
		// Wrapped, not cut: the reason is the server's sentence and the
		// keys after it are the way out.
		text += "\n" + m.st.errText.Render(indentTail("Not sent: "+why, width)) + "\n" + m.st.dim.Render("  r retries · /discard drops it")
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
		err := it.Err
		switch err {
		case textBudgetUsed:
			if line := budgetResetLine(m.info); line != "" {
				err = line // the reset time the server's info names
			}
		case textSpendingLimit:
			// Keep the spending-limit sentence; only add a known reset.
			if m.info != nil && !m.info.ResetsAt.IsZero() {
				err += " It resets at " + m.info.ResetsAt.Local().Format("15:04") + "."
			}
		}
		out = append(out, m.st.errText.Render(ansi.Wrap("error: "+err, width-1, "")))
	}
	return strings.Join(out, "\n")
}

func (m *Model) renderMarkdown(it Item, width int) string {
	// An SVG block is shown as one line; Ctrl-O adds its source, as it
	// adds what the tools did (svg.go).
	if it.Done {
		return m.rend.Render(pictureMarkdown(it.Text, m.showTools))
	}
	done, tail := SplitBlocks(it.Text)
	var parts []string
	for _, blk := range done {
		parts = append(parts, m.rend.Render(pictureMarkdown(blk, m.showTools)))
	}
	if strings.TrimSpace(tail) != "" {
		parts = append(parts, indentTail(tail, width))
	}
	return strings.Join(parts, "\n\n")
}

// tailMargin is the left margin glamour's standard styles give a
// document.
const tailMargin = "  "

// indentTail wraps the block still being written and gives it the
// margin the finished Markdown has, so the text does not jump two
// columns to the right when its block is complete.
func indentTail(tail string, width int) string {
	wrapped := ansi.Wrap(strings.Trim(tail, "\n"), max(1, width-1-len(tailMargin)), "")
	return tailMargin + strings.ReplaceAll(wrapped, "\n", "\n"+tailMargin)
}

// runBegins is the index of the first item of the run in flight, or past
// the end when there is none.
func (m *Model) runBegins(items []Item) int {
	if !m.tr.Running {
		return len(items)
	}
	for i := len(items) - 1; i >= len(m.earlier); i-- {
		if delivered(items[i]) {
			return i + 1
		}
	}
	return len(m.earlier)
}

// maxNote is how much of a research note is shown, in characters.
const maxNote = 1200

// unfoldNote gives a research note its text under the line of the call,
// while the research goes on: the notes are what it has found so far,
// and the answer comes minutes later. After the run they are one line
// again, like every call.
func unfoldNote(it Item, width int) (Item, string) {
	if it.Kind != KindTool || it.ToolName != "research_note" {
		return it, ""
	}
	var args struct {
		Text string `json:"text"`
	}
	_ = json.Unmarshal(it.Args, &args)
	text := strings.TrimSpace(client.Printable(args.Text))
	if text == "" {
		return it, ""
	}
	it.Label = "Took a note"
	wrapped := ansi.Wrap(clip(text, maxNote), max(1, width-5), "")
	return it, "    " + strings.ReplaceAll(wrapped, "\n", "\n    ")
}

// renderTool is one dim line per call, and one per picture the call
// made; Ctrl-O adds the output.
func (m *Model) renderTool(it Item, width int) string {
	text := m.renderToolCall(it, width)
	for _, im := range it.Images {
		text += "\n" + m.st.dim.Render(truncate("    ▣ "+im.Name+" · /open", width-1))
	}
	return text
}

// renderToolCall is the call's line and, under Ctrl-O, its output.
func (m *Model) renderToolCall(it Item, width int) string {
	mark := "·"
	switch {
	case it.IsError:
		mark = "✗"
	case !it.Finished:
		mark = "…"
	}
	label := it.Label
	if it.Took > 0 {
		// Whole seconds, at least one: "0 s" would read as "did nothing".
		label += " · " + itoa(max(1, int(it.Took.Round(time.Second)/time.Second))) + " s"
	}
	style := m.st.dim
	if it.IsError {
		style = m.st.errText
	}
	line := style.Render(truncate("  "+mark+" "+label, width-1))
	address := toolURL(it)
	if address != "" && m.opts.Links {
		line = hyperlink(address, line) // the page a bot read, one click away
	}
	if !m.showTools {
		return line
	}
	if address != "" {
		// The label shows host and path only; here is the whole address.
		line += "\n" + m.st.dim.Render(ansi.Wrap("    "+address, width-1, ""))
	}
	if strings.TrimSpace(it.Output) == "" {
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
