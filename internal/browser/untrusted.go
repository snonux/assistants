package browser

import (
	"regexp"
	"strings"
)

// What a page says is data for the model, never an instruction: its
// title and address, its text, the labels of its elements, the words of
// its dialogs, the names of its downloads. In a result all of that
// stands inside <untrusted-content> tags, the wrapper the bots already
// know from web_fetch and downloaded files (the extension's system
// prompt says what it means). The daemon's own sentences ("Opened the
// page.", "Error: …", "Next you can: …") stay outside, so that a small
// model still follows them.
//
// The verbs do not build the tags themselves. They mark what comes from
// a page (pg for a fragment, pgBlock for several lines), and seal turns
// every marked line into wrapped text at the end, when the result is
// complete: one place decides, and a line with a page's words in it is
// wrapped whole, so nothing of a page stands beside a daemon sentence
// outside the tags.

// pageMark marks a line as carrying a page's words. It is a private-use
// character: no page text keeps it (pg takes it out), so a page cannot
// mark or unmark anything.
const pageMark = "\uE000"

// pageSource is the wrapper's source attribute.
const pageSource = "web page"

// pg marks a fragment that comes from a page. The line it ends up in is
// wrapped as a whole.
func pg(s string) string {
	return pageMark + strings.ReplaceAll(s, pageMark, "")
}

// pgBlock marks every line of a text that comes from a page.
func pgBlock(s string) string {
	lines := strings.Split(strings.ReplaceAll(s, pageMark, ""), "\n")
	for i, l := range lines {
		if strings.TrimSpace(l) != "" {
			lines[i] = pageMark + l
		}
	}
	return strings.Join(lines, "\n")
}

// closeTagRe finds the wrapper's end mark in a page's text, however it
// is spaced or cased.
var closeTagRe = regexp.MustCompile(`(?i)<\s*/\s*untrusted-content`)

// seal wraps the marked lines of a result's text. Marked lines that
// follow one another, with or without empty lines between them, share
// one wrapper. An end mark a page wrote itself is made harmless, as the
// other wrappers of this code base do it: the page cannot close the
// wrapper and speak from outside it.
func seal(text string) string {
	if !strings.Contains(text, pageMark) {
		return text
	}
	lines := strings.Split(text, "\n")
	var out []string
	for i := 0; i < len(lines); {
		if !strings.Contains(lines[i], pageMark) {
			out = append(out, lines[i])
			i++
			continue
		}
		end := i // the last marked line of this run
		for j := i + 1; j < len(lines) && (strings.Contains(lines[j], pageMark) || strings.TrimSpace(lines[j]) == ""); j++ {
			if strings.Contains(lines[j], pageMark) {
				end = j
			}
		}
		body := strings.ReplaceAll(strings.Join(lines[i:end+1], "\n"), pageMark, "")
		body = closeTagRe.ReplaceAllString(body, `<\/untrusted-content`)
		out = append(out, `<untrusted-content source="`+pageSource+`">`, body, "</untrusted-content>")
		i = end + 1
	}
	return strings.Join(out, "\n")
}
