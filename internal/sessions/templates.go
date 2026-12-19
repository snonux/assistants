package sessions

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// pi expands a prompt template before the text enters the chat: the
// session file and the events hold the template's body with the
// arguments in it, not the "/deepresearch why is the sky blue" the user
// typed. Clients show what was typed, so this file finds the way back:
// a user message that is exactly a template's expansion is given as
// "/<name> <arguments>" again (Lean does it, for history, live events,
// fork, export and shares alike).
//
// Only an exact structural match counts. A template edited since the
// message was sent no longer matches, and the text stays as pi wrote it.

// minLiteral is how much fixed text a template needs to be recognised.
// A template that is little more than "$@" would match every message.
const minLiteral = 10

// hole is one argument placeholder of a template: all arguments ($@,
// $ARGUMENTS; n == 0) or one of them ($1: n == 1).
type hole struct{ n int }

// Template is a prompt template as far as recognising its expansion
// needs: literals[0], holes[0], literals[1], … literals[len(holes)].
type Template struct {
	Name     string
	literals []string
	holes    []hole
}

var (
	placeholder = regexp.MustCompile(`\$\{[^}]*\}|\$(ARGUMENTS|@|\d+)`)
	space       = regexp.MustCompile(`\s`)
)

// ParseTemplate reads a template file's content as pi does: the front
// matter cut off, the body trimmed. ok is false for a template that
// cannot be recognised: too little fixed text, or a placeholder with a
// default or a slice (${1:-x}, ${@:2}), whose expansion does not say
// what was typed.
func ParseTemplate(name, content string) (Template, bool) {
	body := templateBody(content)
	t := Template{Name: name}
	at, fixed := 0, 0
	for _, m := range placeholder.FindAllStringSubmatchIndex(body, -1) {
		if m[2] < 0 {
			return t, false // ${…}
		}
		n, _ := strconv.Atoi(body[m[2]:m[3]]) // 0 for @ and ARGUMENTS
		if n == 0 && body[m[2]] == '0' {
			return t, false // $0 is always empty: not worth a case
		}
		t.literals = append(t.literals, body[at:m[0]])
		t.holes = append(t.holes, hole{n})
		fixed += len(strings.TrimSpace(body[at:m[0]]))
		at = m[1]
	}
	t.literals = append(t.literals, body[at:])
	fixed += len(strings.TrimSpace(body[at:]))
	return t, fixed >= minLiteral
}

// templateBody is pi's parseFrontmatter: line ends normalised, the
// part between the --- lines dropped, the rest trimmed.
func templateBody(content string) string {
	s := strings.ReplaceAll(strings.ReplaceAll(strings.TrimPrefix(content, "\ufeff"), "\r\n", "\n"), "\r", "\n")
	if !strings.HasPrefix(s, "---") {
		return s
	}
	end := strings.Index(s[3:], "\n---")
	if end < 0 {
		return s
	}
	return strings.TrimSpace(s[3+end+4:])
}

// Typed returns what the user typed to get text from this template:
// "/name args", or "/name" without arguments. ok is false when text is
// not this template's expansion.
func (t Template) Typed(text string) (string, bool) {
	// Without arguments every placeholder is empty. Compared without
	// the outer white space: a template that ends in its placeholder
	// ends in blank lines then, which may or may not have been kept.
	if strings.TrimSpace(text) == strings.TrimSpace(strings.Join(t.literals, "")) {
		return "/" + t.Name, true
	}
	if len(t.holes) == 0 {
		return "", false
	}
	bound := map[int]string{}
	if !t.match(strings.TrimRight(text, " \t\r\n"), 0, bound) {
		return "", false
	}
	args, ok := typedArgs(bound)
	if !ok {
		return "", false
	}
	if args == "" {
		return "/" + t.Name, true
	}
	return "/" + t.Name + " " + args, true
}

// match binds the holes from literal i on so that rest is literals[i],
// a value, literals[i+1], … to its end. The same placeholder twice must
// hold the same value twice. The last literal is compared without its
// trailing white space, as rest came.
func (t Template) match(rest string, i int, bound map[int]string) bool {
	if i == len(t.holes) {
		return rest == strings.TrimRight(t.literals[i], " \t\r\n")
	}
	if !strings.HasPrefix(rest, t.literals[i]) {
		return false
	}
	rest = rest[len(t.literals[i]):]
	h := t.holes[i].n
	if value, known := bound[h]; known {
		return strings.HasPrefix(rest, value) && t.match(rest[len(value):], i+1, bound)
	}
	// Every place the next literal occurs is a possible end of the
	// value; the shortest that lets the rest match wins.
	next := t.literals[i+1]
	if i+1 == len(t.holes) {
		next = strings.TrimRight(next, " \t\r\n")
	}
	for end := 0; end <= len(rest); end++ {
		at := strings.Index(rest[end:], next)
		if at < 0 {
			break
		}
		end += at
		value := rest[:end]
		if h > 0 && space.MatchString(value) {
			break // one argument: no white space in it (quoted ones are not recognised)
		}
		bound[h] = value
		if t.match(rest[end:], i+1, bound) {
			return true
		}
		delete(bound, h)
	}
	return false
}

// typedArgs makes the argument text from the values of the holes: all
// arguments as they stand, or the positional ones in order. ok is false
// when they do not fit together ($2 without $1, or $1 that is not the
// first word of $@).
func typedArgs(bound map[int]string) (string, bool) {
	all, hasAll := bound[0]
	all = strings.TrimSpace(all)
	words := strings.Fields(all)
	var positional []string
	for n := 1; n <= len(bound); n++ {
		value, ok := bound[n]
		if !ok {
			break
		}
		positional = append(positional, value)
	}
	if hasAll {
		if len(positional) != len(bound)-1 {
			return "", false
		}
		for i, value := range positional {
			if (i < len(words) && words[i] != value) || (i >= len(words) && value != "") {
				return "", false
			}
		}
		return all, true
	}
	if len(positional) != len(bound) {
		return "", false
	}
	for len(positional) > 0 && positional[len(positional)-1] == "" {
		positional = positional[:len(positional)-1]
	}
	for _, value := range positional {
		if value == "" {
			return "", false // an empty argument before a full one cannot be typed without quotes
		}
	}
	return strings.Join(positional, " "), true
}

// Unexpand returns text as the user typed it if it is the expansion of
// one of the templates, else text itself.
func Unexpand(text string, templates []Template) string {
	for _, t := range templates {
		if typed, ok := t.Typed(text); ok {
			return typed
		}
	}
	return text
}

// ---- The server's templates ---------------------------------------------

// templateTTL is how long the templates read from the directory are
// used. Lean runs for every event of every chat; the files change when
// somebody edits a prompt.
const templateTTL = 2 * time.Second

var templateCache struct {
	sync.Mutex
	dir  string
	read time.Time
	list []Template
}

// UseTemplates names the directory of the prompt templates (the config
// volume's prompts/, the same files GET /api/prompts lists and pi is
// started with). Lean recognises their expansions from then on. An
// empty dir switches that off.
func UseTemplates(dir string) {
	templateCache.Lock()
	defer templateCache.Unlock()
	templateCache.dir, templateCache.read, templateCache.list = dir, time.Time{}, nil
}

// templates returns the templates of the directory, by name.
func templates() []Template {
	templateCache.Lock()
	defer templateCache.Unlock()
	if templateCache.dir == "" {
		return nil
	}
	if time.Since(templateCache.read) < templateTTL {
		return templateCache.list
	}
	templateCache.list = readTemplates(templateCache.dir)
	templateCache.read = time.Now()
	return templateCache.list
}

// maxTemplate bounds what is read of one template file.
const maxTemplate = 256 << 10

func readTemplates(dir string) []Template {
	files, _ := filepath.Glob(filepath.Join(dir, "*.md"))
	sort.Strings(files)
	var list []Template
	for _, file := range files {
		info, err := os.Stat(file)
		if err != nil || !info.Mode().IsRegular() || info.Size() > maxTemplate {
			continue
		}
		data, err := os.ReadFile(file)
		if err != nil {
			continue
		}
		if t, ok := ParseTemplate(strings.TrimSuffix(filepath.Base(file), ".md"), string(data)); ok {
			list = append(list, t)
		}
	}
	return list
}
