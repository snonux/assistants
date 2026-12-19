// Package speech reads answers aloud: Text turns Markdown into the
// sentences to say, and Speaker hands them to an external command.
//
// Text follows testdata/speech_cases.md at the top of the repository,
// and the cases next to it are run by all three clients: an answer
// sounds the same in the browser, on the phone and here.
package speech

import (
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

var (
	quoteMarks = regexp.MustCompile(`^(?: {0,3}> ?)+`)
	fenceOpen  = regexp.MustCompile("^ {0,3}(```+|~~~+)(.*)$")
	fenceLang  = regexp.MustCompile(`^[A-Za-z0-9_+#.-]*$`)
	heading    = regexp.MustCompile(`^ {0,3}#{1,6}\s+(.*)$`)
	listItem   = regexp.MustCompile(`^\s*(?:[-*+]|\d{1,9}[.)])\s+(.*)$`)
	taskMark   = regexp.MustCompile(`^\[[ xX]\]\s+`)
	tableCell  = regexp.MustCompile(`^:?-+:?$`)

	link      = regexp.MustCompile(`!?\[([^\]]{0,1000})\]\((?:[^()\s]|\([^()\s]*\))*(?:\s+"[^"]*")?\s*\)`)
	tag       = regexp.MustCompile(`<[A-Za-z/][^<>]*>`)
	bareURL   = regexp.MustCompile(`https?://[^\s<>]*[^\s<>.,;:!?)\]"']`)
	emptyPair = regexp.MustCompile(`\(\s*\)|\[\s*\]`)
	spaces    = regexp.MustCompile(`\s+`)
	// White space before a mark goes only where the mark ends a word
	// ("is ." after a dropped address), not in "go test ./...": the
	// shared cases want it so.
	spaceDot = regexp.MustCompile(`\s+([.,;:!?])(\s|$)`)
)

// Text returns what to say for a Markdown answer, sentence by
// sentence: code is "code block", a table "Table, N rows", an SVG
// "picture"; links are read by their text; marks, bare addresses and
// emojis are not read at all.
func Text(markdown string) []string {
	p := &parser{out: []string{}}
	p.lines = strings.Split(strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(markdown), "\n")
	for i := range p.lines {
		p.lines[i] = quoteMarks.ReplaceAllString(p.lines[i], "")
	}
	for p.at < len(p.lines) {
		p.line()
	}
	p.endParagraph()
	return p.out
}

// parser walks the lines; para is the paragraph being collected.
type parser struct {
	lines []string
	at    int
	para  []string
	out   []string
}

// line handles the line at p.at by the first rule that fits and moves
// past everything that rule takes.
func (p *parser) line() {
	line := p.lines[p.at]
	p.at++
	if strings.TrimSpace(line) == "" {
		p.endParagraph()
		return
	}
	if m := fenceOpen.FindStringSubmatch(line); m != nil && fenceLang.MatchString(strings.TrimSpace(m[2])) {
		p.endParagraph()
		p.out = append(p.out, p.fence(m[1], strings.TrimSpace(m[2])))
		return
	}
	if m := heading.FindStringSubmatch(line); m != nil {
		p.endParagraph()
		if s := clean(strings.TrimRight(m[1], "# \t")); speakable(s) {
			p.out = append(p.out, s) // one sentence: "Step 1. Build" is not two
		}
		return
	}
	if isRule(line) {
		p.endParagraph()
		return
	}
	if m := listItem.FindStringSubmatch(line); m != nil {
		p.endParagraph()
		p.para = []string{taskMark.ReplaceAllString(m[1], "")}
		return
	}
	if strings.Contains(line, "|") && p.at < len(p.lines) && isSeparator(p.lines[p.at]) {
		p.endParagraph()
		p.out = append(p.out, p.table())
		return
	}
	p.para = append(p.para, line)
}

// fence skips to the closing fence (or the end) and names the block.
func (p *parser) fence(marker, lang string) string {
	var body []string
	for p.at < len(p.lines) {
		line := p.lines[p.at]
		p.at++
		if m := fenceOpen.FindStringSubmatch(line); m != nil && m[1][0] == marker[0] && len(m[1]) >= len(marker) && strings.TrimSpace(m[2]) == "" {
			break
		}
		body = append(body, line)
	}
	if IsSVG(lang, strings.Join(body, "\n")) {
		return "picture"
	}
	return "code block"
}

// IsSVG reports whether a fenced block is an SVG document: by its
// language, or by its content when the language is one a model also
// uses for SVG (xml, html, none).
func IsSVG(lang, content string) bool {
	lang = strings.ToLower(lang)
	if lang == "svg" {
		return true
	}
	if lang != "xml" && lang != "html" && lang != "" {
		return false
	}
	content = strings.TrimSpace(content)
	starts := strings.HasPrefix(content, "<svg") || (strings.HasPrefix(content, "<?xml") && strings.Contains(content, "<svg"))
	return starts && strings.HasSuffix(content, "</svg>")
}

// table is called on the separator line; it counts the rows after it.
func (p *parser) table() string {
	p.at++ // the separator
	rows := 0
	for p.at < len(p.lines) && strings.TrimSpace(p.lines[p.at]) != "" && strings.Contains(p.lines[p.at], "|") {
		rows++
		p.at++
	}
	if rows == 1 {
		return "Table, 1 row"
	}
	return "Table, " + strconv.Itoa(rows) + " rows"
}

func (p *parser) endParagraph() {
	if len(p.para) > 0 {
		p.out = append(p.out, split(clean(strings.Join(p.para, " ")))...)
		p.para = nil
	}
}

// isRule matches ---, * * *, ___: three or more of one mark.
func isRule(line string) bool {
	indent := len(line) - len(strings.TrimLeft(line, " "))
	marks := strings.Join(strings.Fields(line), "")
	if indent > 3 || len(marks) < 3 || !strings.ContainsRune("-*_", rune(marks[0])) {
		return false
	}
	return strings.Trim(marks, marks[:1]) == ""
}

// isSeparator matches the line under a table's head: |---|:--:|.
func isSeparator(line string) bool {
	if !strings.Contains(line, "-") {
		return false
	}
	line = strings.TrimSpace(line)
	line = strings.TrimSuffix(strings.TrimPrefix(line, "|"), "|")
	for _, cell := range strings.Split(line, "|") {
		if !tableCell.MatchString(strings.TrimSpace(cell)) {
			return false
		}
	}
	return true
}

// clean removes what is Markdown and not language.
func clean(s string) string {
	s = link.ReplaceAllString(s, "$1")
	s = tag.ReplaceAllString(s, " ")
	s = bareURL.ReplaceAllString(s, "")
	s = emptyPair.ReplaceAllString(s, "")
	s = strings.NewReplacer("`", "", "*", "", "~~", "").Replace(s)
	s = dropUnderscores(s)
	s = strings.Map(func(r rune) rune {
		if isEmoji(r) {
			return -1
		}
		return r
	}, s)
	s = spaces.ReplaceAllString(s, " ")
	s = spaceDot.ReplaceAllString(s, "$1$2")
	return strings.TrimSpace(s)
}

// dropUnderscores removes the emphasis marks and keeps the underscore
// of my_function_name: one between letters or digits.
func dropUnderscores(s string) string {
	rs := []rune(s)
	word := func(i int) bool { return i >= 0 && i < len(rs) && (unicode.IsLetter(rs[i]) || unicode.IsNumber(rs[i])) }
	out := make([]rune, 0, len(rs))
	for i, r := range rs {
		if r != '_' || (word(i-1) && word(i+1)) {
			out = append(out, r)
		}
	}
	return string(out)
}

func isEmoji(r rune) bool {
	switch {
	case r >= 0x1F000 && r <= 0x1FAFF, r >= 0x2300 && r <= 0x23FF, r >= 0x2600 && r <= 0x27BF,
		r >= 0x2B00 && r <= 0x2BFF, r >= 0xFE00 && r <= 0xFE0F, r == 0x200D, r == 0x20E3,
		r >= 0xE0020 && r <= 0xE007F:
		return true
	}
	return false
}

// split cuts cleaned text into sentences. A sentence ends after . ! ?
// or … (and the quotes or brackets closing it) when white space and
// then something other than a lowercase letter follows: "e.g. this"
// stays whole, without any list of abbreviations.
func split(text string) []string {
	rs := []rune(text)
	var out []string
	start := 0
	emit := func(end int) {
		if s := strings.TrimSpace(string(rs[start:end])); speakable(s) {
			out = append(out, s)
		}
		start = end
	}
	for i := 0; i < len(rs); i++ {
		if !strings.ContainsRune(".!?…", rs[i]) {
			continue
		}
		j := i + 1
		for j < len(rs) && strings.ContainsRune(".!?…", rs[j]) {
			j++
		}
		for j < len(rs) && strings.ContainsRune(`"')]”’»`, rs[j]) {
			j++
		}
		k := j
		for k < len(rs) && unicode.IsSpace(rs[k]) {
			k++
		}
		if k < len(rs) && k > j && !unicode.IsLower(rs[k]) {
			emit(j)
		}
		i = j - 1
	}
	emit(len(rs))
	return out
}

// speakable: there is a letter or a digit to say.
func speakable(s string) bool {
	return strings.ContainsFunc(s, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsNumber(r) })
}
