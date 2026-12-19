package tui

import (
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/snonux/assistants/internal/speech"
)

// An answer may hold a picture as SVG source in a fenced block. A
// terminal cannot draw it, and forty lines of path data are not worth
// reading: the block is shown as one line that says what it is and how
// to get at it (/save, /open), and Ctrl-O shows the source, as it shows
// what the tools did.

// Limits past which a block is not taken for a picture but shown as
// the code it is: these are what a converter would choke on (or be
// made to choke on).
const (
	maxSVGBytes    = 512 << 10
	maxSVGElements = 5000
	maxSVGUses     = 200
)

// fenced is a closed fenced block of a Markdown text.
type fenced struct {
	first, last int // the lines of the opening and the closing fence
	lang, body  string
}

// fencedBlocks finds the closed fenced blocks; one still open (an
// answer being written) is not listed.
func fencedBlocks(lines []string) []fenced {
	var out []fenced
	open := -1
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if !strings.HasPrefix(trimmed, "```") && !strings.HasPrefix(trimmed, "~~~") {
			continue
		}
		if open < 0 {
			open = i
			continue
		}
		lang := strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(lines[open]), "`~"))
		out = append(out, fenced{first: open, last: i, lang: lang, body: strings.Join(lines[open+1:i], "\n")})
		open = -1
	}
	return out
}

// isPicture reports whether a fenced block is an SVG document that
// may be handled as a picture. A document type or an entity (the way
// to make a small file expand without end, or read other files), a
// huge file and one with thousands of elements or references are
// refused: they stay code.
func isPicture(b fenced) bool {
	if !speech.IsSVG(b.lang, b.body) || !strings.Contains(b.body, "<svg") || len(b.body) > maxSVGBytes {
		return false
	}
	upper := strings.ToUpper(b.body)
	if strings.Contains(upper, "<!DOCTYPE") || strings.Contains(upper, "<!ENTITY") {
		return false
	}
	return countElements(b.body) <= maxSVGElements && strings.Count(strings.ToLower(b.body), "<use") <= maxSVGUses
}

// countElements counts opening tags the cheap way: a "<" before a letter.
func countElements(s string) int {
	n := 0
	for i := 0; i+1 < len(s); i++ {
		if c := s[i+1] | 0x20; s[i] == '<' && c >= 'a' && c <= 'z' {
			n++
		}
	}
	return n
}

// svgPictures returns the sources of the pictures in a Markdown text.
func svgPictures(md string) []string {
	var out []string
	for _, b := range fencedBlocks(strings.Split(md, "\n")) {
		if isPicture(b) {
			out = append(out, strings.TrimSpace(b.body))
		}
	}
	return out
}

var (
	svgTag     = regexp.MustCompile(`(?s)<svg\b[^>]*>`)
	svgWidth   = regexp.MustCompile(`\swidth\s*=\s*["']\s*([0-9]+(?:\.[0-9]+)?)(?:px)?\s*["']`)
	svgHeight  = regexp.MustCompile(`\sheight\s*=\s*["']\s*([0-9]+(?:\.[0-9]+)?)(?:px)?\s*["']`)
	svgViewBox = regexp.MustCompile(`\sviewBox\s*=\s*["']\s*-?[0-9.]+[\s,]+-?[0-9.]+[\s,]+([0-9]+(?:\.[0-9]+)?)[\s,]+([0-9]+(?:\.[0-9]+)?)\s*["']`)
)

// svgSize reads the picture's size from width and height, else from
// the viewBox; "" when the document says neither. Only numbers get
// out of here: the source is a model's text.
func svgSize(src string) string {
	tag := svgTag.FindString(src)
	w, h := svgWidth.FindStringSubmatch(tag), svgHeight.FindStringSubmatch(tag)
	if w != nil && h != nil {
		return roundNumber(w[1]) + "×" + roundNumber(h[1])
	}
	if vb := svgViewBox.FindStringSubmatch(tag); vb != nil {
		return roundNumber(vb[1]) + "×" + roundNumber(vb[2])
	}
	return ""
}

func roundNumber(s string) string {
	f, err := strconv.ParseFloat(s, 64)
	if err != nil || f > 1e6 {
		return "?"
	}
	return strconv.Itoa(int(math.Round(f)))
}

// byteSize writes a file size the short way: 850 B, 1.2 kB, 0.4 MB.
func byteSize(n int) string {
	switch {
	case n < 1000:
		return strconv.Itoa(n) + " B"
	case n < 1000_000:
		return strconv.FormatFloat(float64(n)/1000, 'f', 1, 64) + " kB"
	}
	return strconv.FormatFloat(float64(n)/1e6, 'f', 1, 64) + " MB"
}

// svgLine is the line that stands for a picture.
func svgLine(src string, sourceShown bool) string {
	line := "▣ SVG picture"
	if size := svgSize(src); size != "" {
		line += " " + size
	}
	line += " (" + byteSize(len(src)) + ") · /save · /open"
	if !sourceShown {
		line += " · Ctrl-O source"
	}
	return line
}

// pictureMarkdown replaces every SVG block of a Markdown text by its
// line; with source set the block follows the line.
func pictureMarkdown(md string, source bool) string {
	if !strings.Contains(md, "<svg") {
		return md // the common case: nothing to look for
	}
	lines := strings.Split(md, "\n")
	var out []string
	next := 0
	for _, b := range fencedBlocks(lines) {
		if !isPicture(b) {
			continue
		}
		out = append(out, lines[next:b.first]...)
		out = append(out, "", svgLine(strings.TrimSpace(b.body), source), "")
		if source {
			out = append(out, lines[b.first:b.last+1]...)
		}
		next = b.last + 1
	}
	return strings.Join(append(out, lines[next:]...), "\n")
}
