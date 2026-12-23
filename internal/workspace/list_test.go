package workspace

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

// fill puts n files into dir, enough of them to use up a whole search.
func fill(t *testing.T, root, dir string, n int) {
	t.Helper()
	for i := range n {
		put(t, root, fmt.Sprintf("%s/f%04d.js", dir, i), "")
	}
}

func searchFor(t *testing.T, w *Workspace, dir string) string {
	t.Helper()
	return callPath(t, w, "local_search", Args{Path: dir, Query: "needle"})
}

func lacks(t *testing.T, got string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(got, want) {
			t.Errorf("lacks %q: %s", want, got)
		}
	}
}

func TestSearchReadsOwnFilesBeforeDependencies(t *testing.T) {
	dir, w := project(t)
	put(t, dir, "src/main.js", "the needle")
	put(t, dir, "vendor/v.js", "a needle")
	put(t, dir, "web/node_modules/w.js", "a needle")
	fill(t, dir, "node_modules/dep", 4100)
	got := searchFor(t, w, ".")
	lacks(t, got, "src/main.js:1: the needle", "[truncated", "4000 entries", "the rest of node_modules", "vendor", "web/node_modules")
}

func TestSearchIncludesDependenciesThatFit(t *testing.T) {
	dir, w := project(t)
	put(t, dir, "src/main.js", "the needle")
	put(t, dir, "node_modules/dep/node_modules/inner/i.js", "deep needle")
	put(t, dir, ".venv/needle.py", "x")
	want := "src/main.js:1: the needle\n.venv/needle.py\nnode_modules/dep/node_modules/inner/i.js:1: deep needle"
	if got := searchFor(t, w, "."); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	// Naming the directory searches it like any other.
	if got := searchFor(t, w, "node_modules/dep"); got != "node_modules/dep/node_modules/inner/i.js:1: deep needle" {
		t.Error(got)
	}
	// A directory that is put off is still found by its name, once.
	if got := callPath(t, w, "local_search", Args{Path: ".", Query: ".venv"}); got != ".venv" {
		t.Error(got)
	}
}

func TestSearchSaysWhereItStopped(t *testing.T) {
	dir, w := project(t)
	fill(t, dir, "aaa", 4100)
	put(t, dir, "src/main.js", "the needle")
	got := searchFor(t, w, ".")
	lacks(t, got, "[truncated", "4000 entries", "after aaa/f3", "the rest of the workspace")

	// Only the first few of many put-off directories are named.
	for i := range 9 {
		put(t, dir, fmt.Sprintf("aa%d/vendor/v.js", i), "")
	}
	got = searchFor(t, w, ".")
	lacks(t, got, "aa0/vendor", "and 4 more")
	if strings.Contains(got, "aa8/vendor") {
		t.Error(got)
	}
}

func TestLongResultsAreCutWithAReason(t *testing.T) {
	dir, w := project(t)
	put(t, dir, "a.txt", strings.Repeat("needle and some text\n", 4000))
	put(t, dir, ".env", "x")
	got := searchFor(t, w, ".")
	lacks(t, got, "[truncated", "48 KiB", "protected name: 1")
	if n := strings.Count(got, "[truncated"); n != 1 || len(got) > maxOutput+1024 {
		t.Errorf("%d marks in %d bytes", n, len(got))
	}
}

func TestListKeepsNameOrder(t *testing.T) {
	dir, w := project(t)
	for _, p := range []string{"a.js", "node_modules/x.js", "src/main.js"} {
		put(t, dir, p, "x")
	}
	if got := callPath(t, w, "local_list", Args{Path: "."}); got != "a.js\nnode_modules\nsrc" {
		t.Error(got)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if got := w.list(ctx, Args{Path: "."}, false); !strings.Contains(got, "cancelled") {
		t.Error(got)
	}
}

// The size is checked before an entry, so the last one has no later check.
func TestListCutAtItsLastEntry(t *testing.T) {
	dir, w := project(t)
	for i := range 245 {
		put(t, dir, fmt.Sprintf("%03d%s", i, strings.Repeat("a", 197)), "")
	}
	if got := callPath(t, w, "local_list", Args{Path: "."}); !strings.Contains(got, "[truncated") {
		t.Errorf("cut without a note: %d bytes, end %q", len(got), got[len(got)-40:])
	}
}
