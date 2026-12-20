package cli

import (
	"encoding/json"
	"io"
	"strings"

	"git.buetow.org/assistants/internal/client"
	"git.buetow.org/assistants/internal/tui"
)

// answerWriter prints the assistant's text. On a pipe it streams the
// raw Markdown as it arrives. On a terminal it also streams, but shows
// each Markdown block rendered once the block is finished (glamour is
// too slow per token and cannot render half a block well); the last
// block comes out when the message ends.
type answerWriter struct {
	activity *activityLine
	w        io.Writer
	render   *tui.Renderer // nil: print raw text
	all      strings.Builder
	cur      strings.Builder // the message being streamed
	done     int             // blocks of cur already printed (rendered mode)
	endsNL   bool
}

func newAnswerWriter(w io.Writer, render *tui.Renderer) *answerWriter {
	return &answerWriter{w: w, render: render, endsNL: true}
}

// newMessage starts the next assistant message of the run. Messages are
// separated by a blank line, so two answers around a tool call do not
// run together.
func (a *answerWriter) newMessage() {
	if a.activity != nil && a.activity.phase != "" {
		defer a.activity.show(a.activity.phase)
	}
	a.endMessage()
	if a.all.Len() > 0 {
		a.emit("\n\n")
		a.all.WriteString("\n\n")
	}
}

// delta prints a piece of the answer. The raw text is kept for --json,
// which a program reads; what reaches the terminal or a pipe is made
// printable first, because a model (or a web page behind it) can emit
// escape sequences such as OSC 52, and glamour adds its own only after.
func (a *answerWriter) delta(text string) {
	// Markdown may be buffered until an entire paragraph is ready.
	if a.activity != nil && a.activity.phase != "" && text != "" {
		a.activity.show("Answering…")
	}
	a.all.WriteString(text)
	text = client.Printable(text)
	if a.render == nil {
		a.emit(text)
		return
	}
	a.cur.WriteString(text)
	blocks, _ := tui.SplitBlocks(a.cur.String())
	for ; a.done < len(blocks); a.done++ {
		a.emit(a.render.Render(blocks[a.done]) + "\n\n")
	}
}

// endMessage prints what is left of the current message.
func (a *answerWriter) endMessage() {
	if a.render != nil && a.cur.Len() > 0 {
		blocks, tail := tui.SplitBlocks(a.cur.String())
		rest := append([]string(nil), blocks[min(a.done, len(blocks)):]...)
		if strings.TrimSpace(tail) != "" {
			rest = append(rest, tail)
		}
		if len(rest) > 0 {
			a.emit(a.render.Render(strings.Join(rest, "\n\n")))
		}
	}
	a.cur.Reset()
	a.done = 0
}

// finish ends the output with a newline, as a Unix tool should.
func (a *answerWriter) finish() {
	a.activity.clear()
	a.endMessage()
	if !a.endsNL {
		a.emit("\n")
	}
}

func (a *answerWriter) emit(s string) {
	if s == "" {
		return
	}
	a.activity.clear()
	_, _ = io.WriteString(a.w, s)
	a.endsNL = strings.HasSuffix(s, "\n")
}

func (a *answerWriter) text() string { return a.all.String() }

// toolInfo is one tool call in the --json result.
type toolInfo struct {
	ID      string          `json:"id,omitempty"`
	Name    string          `json:"name"`
	Label   string          `json:"label"`
	Args    json.RawMessage `json:"args,omitempty"`
	IsError bool            `json:"is_error,omitempty"`
}

// askResult is what `ask --json` prints once.
type askResult struct {
	Bot    string `json:"bot"`
	ChatID string `json:"chat_id"`
	// Temporary: the chat was a temporary one (--temp) and is gone; its
	// id names nothing any more.
	Temporary  bool       `json:"temporary,omitempty"`
	Text       string     `json:"text"`
	Tools      []toolInfo `json:"tools"`
	DurationMS int64      `json:"duration_ms"`
	Aborted    bool       `json:"aborted"`
	// Confirmations: what the bot's browser asked before sending, and
	// how each question ended (yes, no, expired, aborted).
	Confirmations []confirmInfo `json:"confirmations,omitempty"`
	Error         string        `json:"error"`
}
