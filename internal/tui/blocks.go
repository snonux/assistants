package tui

import (
	"regexp"
	"strings"

	"github.com/charmbracelet/glamour"
)

var (
	listMarker = regexp.MustCompile(`^\s*([-*+]|\d+[.)])\s`)
	fenceLine  = regexp.MustCompile("^\\s*(```|~~~)")
)

// SplitBlocks cuts streamed Markdown into the blocks that are finished
// and the open tail. A block is finished when the next one has begun:
// a blank line alone proves nothing, because a list or a quote goes on
// after it. Fenced code never splits. Glamour is too slow to run per
// token, so callers render the finished blocks once and show the tail
// as plain text.
func SplitBlocks(text string) (done []string, tail string) {
	var cur []string
	inFence, blankSeen := false, false
	for _, line := range strings.Split(text, "\n") {
		switch {
		case inFence:
			cur = append(cur, line)
			if fenceLine.MatchString(line) {
				inFence = false
			}
		case strings.TrimSpace(line) == "":
			if len(cur) > 0 {
				blankSeen = true
				cur = append(cur, line)
			}
		default:
			if blankSeen && !continues(cur, line) {
				done = append(done, strings.TrimRight(strings.Join(cur, "\n"), "\n"))
				cur = nil
			}
			blankSeen = false
			cur = append(cur, line)
			inFence = fenceLine.MatchString(line)
		}
	}
	return done, strings.Join(cur, "\n")
}

// continues reports whether line carries on the block cur across a
// blank line: an indented line or list item after a list.
func continues(cur []string, line string) bool {
	first := ""
	for _, l := range cur {
		if strings.TrimSpace(l) != "" {
			first = l
			break
		}
	}
	inList := listMarker.MatchString(first) || strings.HasPrefix(first, "  ") || strings.HasPrefix(first, "\t")
	return inList && (listMarker.MatchString(line) || strings.HasPrefix(line, "  ") || strings.HasPrefix(line, "\t"))
}

// Renderer turns Markdown into styled terminal text with glamour and
// remembers the result per input, so a block is rendered only once.
type Renderer struct {
	r     *glamour.TermRenderer
	width int
	cache map[string]string
}

// GlamourStyle picks the glamour style: plain without colour, else
// dark or light to match the terminal background.
func GlamourStyle(noColor, dark bool) string {
	switch {
	case noColor:
		return "notty"
	case dark:
		return "dark"
	}
	return "light"
}

// NewRenderer makes a renderer that wraps at width columns.
func NewRenderer(width int, style string) *Renderer {
	if width < 20 {
		width = 20
	}
	r, err := glamour.NewTermRenderer(glamour.WithStandardStyle(style), glamour.WithWordWrap(width))
	if err != nil {
		r = nil // Render then returns the text unchanged
	}
	return &Renderer{r: r, width: width, cache: map[string]string{}}
}

// Render returns md as styled text without the blank lines glamour
// pads around a document.
func (r *Renderer) Render(md string) string {
	if out, ok := r.cache[md]; ok {
		return out
	}
	out := md
	if r.r != nil {
		if s, err := r.r.Render(md); err == nil {
			out = trimTrailingPad(strings.Trim(s, "\n"))
		}
	}
	if len(r.cache) > 2000 { // a long session must not hold every block ever shown
		r.cache = map[string]string{}
	}
	r.cache[md] = out
	return out
}

// trailingPad matches the spaces (and the colour codes around them)
// that glamour adds to fill every line to the full width.
var trailingPad = regexp.MustCompile(`(?:\x1b\[[0-9;]*m| )+$`)

// trimTrailingPad removes that padding. Copying a line out of the
// terminal then yields the text and not 80 columns of blanks. A reset
// is kept when styled text ended the line, so colour cannot leak into
// the next line.
func trimTrailingPad(s string) string {
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		if t := trailingPad.ReplaceAllString(l, ""); t != l {
			if strings.Contains(t, "\x1b[") {
				t += "\x1b[0m"
			}
			lines[i] = t
		}
	}
	return strings.Join(lines, "\n")
}
