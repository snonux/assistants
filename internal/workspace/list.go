package workspace

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"path"
	"slices"
	"strings"
)

const (
	maxEntries = 4000
	maxText    = 8 << 20
)

// dependencies are directories of installed or generated files. They can
// hold more entries than one search may visit, so a search comes to them
// after the project's own files. Naming one in the path searches it first.
var dependencies = map[string]bool{
	"node_modules": true, "bower_components": true, "vendor": true, "target": true,
	".venv": true, "venv": true, ".tox": true, "__pycache__": true, "site-packages": true,
	".gradle": true, ".terraform": true, ".next": true, "dist": true, "build": true,
}

var errLimit = errors.New("limit")

// A walk is one local_list or local_search call.
type walk struct {
	w      *Workspace
	ctx    context.Context
	from   string // where the current pass started
	search bool
	query  string

	out           strings.Builder
	count, budget int
	// later holds the dependency directories the first pass went around.
	later    []string
	putOff   bool
	stopped  string // the limit that ended the call early
	lastSeen string
	// skipped counts by rule what the model does not get to see. Only the
	// numbers are told: a hidden file's name can be telling in itself.
	skipped map[string]int
}

func (w *Workspace) list(ctx context.Context, a Args, search bool) string {
	if search && a.Query == "" {
		return "Supply a literal search query"
	}
	l := &walk{w: w, ctx: ctx, search: search, query: strings.ToLower(a.Query), budget: maxText, putOff: search, skipped: map[string]int{}}
	l.pass(a.Path)
	l.putOff = false
	for len(l.later) > 0 && l.stopped == "" {
		next := l.later[0]
		l.later = l.later[1:]
		l.pass(next)
	}
	text := l.out.String()
	if len(text) > maxOutput {
		if l.stopped == "" { // the last entry of all went over the limit
			l.stopped = l.limit()
		}
		text = strings.ToValidUTF8(text[:maxOutput], "")
	}
	if text == "" {
		text = "(empty)"
	}
	// The notes come after the cut, so that a long result keeps them.
	return strings.TrimSuffix(text, "\n") + l.truncation() + l.note()
}

func (l *walk) pass(from string) {
	l.from = from
	// visit keeps the reason in stopped; it returns no other error.
	_ = fs.WalkDir(l.w.root.FS(), from, l.visit)
}

// limit names the bound that was reached, or is empty.
func (l *walk) limit() string {
	switch {
	case l.ctx.Err() != nil:
		return "cancelled or out of time"
	case l.count > maxEntries:
		return fmt.Sprintf("%d entries", maxEntries)
	case l.out.Len() > maxOutput:
		return "48 KiB of results"
	case l.budget <= 0:
		return "8 MiB of text"
	}
	return ""
}

func (l *walk) visit(p string, d fs.DirEntry, err error) error {
	l.count++
	if l.stopped = l.limit(); l.stopped != "" {
		return errLimit
	}
	if no := l.hides(p, d, err); no != nil {
		l.skipped[no.rule]++
		if d != nil && d.IsDir() {
			return fs.SkipDir
		}
		return nil
	}
	if p == l.from && d.IsDir() {
		return nil
	}
	l.lastSeen = p
	if !l.search || strings.Contains(strings.ToLower(path.Base(p)), l.query) {
		fmt.Fprintln(&l.out, p)
	}
	if d.IsDir() {
		if l.putOff && dependencies[d.Name()] {
			l.later = append(l.later, p)
			return fs.SkipDir
		}
		if !l.search {
			return fs.SkipDir
		}
		return nil
	}
	if l.search {
		l.grep(p)
	}
	return nil
}

func (l *walk) hides(p string, d fs.DirEntry, err error) *refusal {
	if no := nameRefusal(p); no != nil {
		return no
	}
	if err != nil {
		return broken
	}
	if !d.IsDir() && !d.Type().IsRegular() {
		return odd
	}
	return nil
}

func (l *walk) grep(p string) {
	s, _, no := l.w.read(p)
	if no != nil {
		l.skipped[no.rule]++
		return
	}
	l.budget -= len(s)
	for i, line := range strings.Split(s, "\n") {
		if strings.Contains(strings.ToLower(line), l.query) {
			fmt.Fprintf(&l.out, "%s:%d: %s\n", p, i+1, line)
			if l.out.Len() > maxOutput {
				l.stopped = l.limit()
				return
			}
		}
	}
}

// truncation says which limit ended the call and what it did not come to:
// without that, no match reads as if there were none.
func (l *walk) truncation() string {
	if l.stopped == "" {
		return ""
	}
	verb := "listed"
	if l.search {
		verb = "searched"
	}
	rest := []string{"the rest of " + l.from}
	if l.from == "." {
		rest[0] = "the rest of the workspace"
	}
	// A monorepo can have hundreds of these.
	const named = 5
	rest = append(rest, l.later[:min(named, len(l.later))]...)
	if more := len(l.later) - named; more > 0 {
		rest = append(rest, fmt.Sprintf("and %d more", more))
	}
	after := ""
	if l.lastSeen != "" {
		after = " after " + l.lastSeen
	}
	return fmt.Sprintf("\n[truncated: stopped%s (%s). Not %s: %s. Use a narrower path.]", after, l.stopped, verb, strings.Join(rest, ", "))
}

// note says what was left out and by which rule, so that a missing file is
// not taken for one that does not exist.
func (l *walk) note() string {
	if len(l.skipped) == 0 {
		return ""
	}
	var parts []string
	for _, rule := range slices.Sorted(maps.Keys(l.skipped)) {
		parts = append(parts, fmt.Sprintf("%s: %d", rule, l.skipped[rule]))
	}
	what := "hidden entries"
	if l.search {
		what = "not searched"
	}
	return "\n[" + what + " - " + strings.Join(parts, ", ") + "]"
}
