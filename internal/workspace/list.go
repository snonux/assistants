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

// A walk is one local_list or local_search call.
type walk struct {
	w      *Workspace
	ctx    context.Context
	root   string
	search bool
	query  string

	out           strings.Builder
	count, budget int
	// skipped counts by rule what the model does not get to see. Only the
	// numbers are told: a hidden file's name can be telling in itself.
	skipped map[string]int
}

func (w *Workspace) list(ctx context.Context, a Args, search bool) string {
	if search && a.Query == "" {
		return "Supply a literal search query"
	}
	l := &walk{w: w, ctx: ctx, root: a.Path, search: search, query: strings.ToLower(a.Query), budget: 8 << 20, skipped: map[string]int{}}
	err := fs.WalkDir(w.root.FS(), a.Path, l.visit)
	if err != nil {
		l.out.WriteString("[truncated]")
	}
	text := l.out.String()
	if text == "" {
		text = "(empty)"
	}
	// After bounded, so that a long listing does not cut the note off.
	return strings.TrimSuffix(bounded(text), "\n") + l.note()
}

func (l *walk) visit(p string, d fs.DirEntry, err error) error {
	l.count++
	if l.ctx.Err() != nil || l.count > 4000 || l.out.Len() > maxOutput || l.budget <= 0 {
		return errors.New("limit")
	}
	if no := l.hides(p, d, err); no != nil {
		l.skipped[no.rule]++
		if d != nil && d.IsDir() {
			return fs.SkipDir
		}
		return nil
	}
	if p == l.root && d.IsDir() {
		return nil
	}
	if !l.search || strings.Contains(strings.ToLower(path.Base(p)), l.query) {
		fmt.Fprintln(&l.out, p)
	}
	if d.IsDir() && !l.search {
		return fs.SkipDir
	}
	if l.search && !d.IsDir() {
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
				return
			}
		}
	}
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
