package outline

import (
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var update = flag.Bool("update", false, "rewrite the golden outlines in testdata")

type recorded struct {
	Root   *Node `json:"root"`
	Masked []Ref `json:"masked"`
	Files  []Ref `json:"files"`
}

func load(t *testing.T, name string) (*Node, Options) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name+".ax.json"))
	if err != nil {
		t.Fatal(err)
	}
	var rec recorded
	if err := json.Unmarshal(b, &rec); err != nil {
		t.Fatal(err)
	}
	o := Options{Masked: map[Ref]bool{}, Files: map[Ref]bool{}}
	for _, r := range rec.Masked {
		o.Masked[r] = true
	}
	for _, r := range rec.Files {
		o.Files[r] = true
	}
	return rec.Root, o
}

// TestGolden renders the recorded accessibility trees of the fixture
// pages (recorded from a real Chromium by the browser package's
// TestRecordAXTrees) and compares with the outlines in testdata. Run
// with -update after a deliberate change of the rules, and read the
// diff: these files are what a model sees.
func TestGolden(t *testing.T) {
	files, _ := filepath.Glob("testdata/*.ax.json")
	if len(files) < 8 {
		t.Fatalf("only %d recordings in testdata", len(files))
	}
	for _, f := range files {
		name := strings.TrimSuffix(filepath.Base(f), ".ax.json")
		root, o := load(t, name)
		got := Render(root, o).Text
		golden := filepath.Join("testdata", name+".outline.txt")
		if *update {
			if err := os.WriteFile(golden, []byte(got), 0o644); err != nil {
				t.Fatal(err)
			}
			continue
		}
		want, err := os.ReadFile(golden)
		if err != nil {
			t.Fatal(err)
		}
		if got != string(want) {
			t.Errorf("%s: outline differs from %s:\n--- got ---\n%s\n--- want ---\n%s", name, golden, got, want)
		}
	}
}

func TestOutlineStaysSmall(t *testing.T) {
	for _, name := range []string{"archive", "portal"} {
		root, o := load(t, name)
		out := Render(root, o)
		if len(out.Items) > 80 {
			t.Errorf("%s: %d numbered elements", name, len(out.Items))
		}
		// About 2k tokens at four characters a token.
		if len(out.Text) > 8000 {
			t.Errorf("%s: %d characters", name, len(out.Text))
		}
		if out.Skipped == 0 || !strings.Contains(out.Text, `more elements not listed; use action "find"`) {
			t.Errorf("%s: nothing was left out?", name)
		}
	}
}

func TestReductionRules(t *testing.T) {
	root, o := load(t, "portal")
	out := Render(root, o)
	lines := strings.Split(out.Text, "\n")
	for _, want := range []string{
		"navigation: [1] Section 1 | [2] Section 2 | [3] Section 3 | [4] Section 4 | [5] Section 5 | [6] Section 6 | +34 more",
		"sidebar: [7] Most read 1 |",
		"# The Portal",
		`textbox "Search" (empty)`,
		"links: [15] Story number 1 about the valley | [16] Story number 2 about the valley",
		"| +5 more",
	} {
		if !strings.Contains(out.Text, want) {
			t.Errorf("the portal's outline lacks %q:\n%s", want, out.Text)
		}
	}
	for _, l := range lines {
		// A skip link, a nameless image link, the repeat of a story's
		// link, the heading that only repeats its link, headings inside
		// the sidebar.
		if strings.Contains(l, "Skip to content") || strings.Contains(l, `link ""`) || strings.Contains(l, "(no label)") ||
			strings.HasPrefix(l, "## Story number") || strings.HasPrefix(l, "## Most read") {
			t.Errorf("line should have been dropped: %s", l)
		}
	}
	if n := strings.Count(out.Text, "Story number 1 about the valley"); n != 1 {
		t.Errorf("the first story is listed %d times", n)
	}
	// Six of the 40 sections, six of the 12 most-read, the search box
	// and its button, 40 of the 45 stories; the footer has no room.
	if len(out.Items) != 54 || strings.Contains(out.Text, "footer") {
		t.Errorf("%d items:\n%s", len(out.Items), out.Text)
	}
}

func TestModalHidesThePage(t *testing.T) {
	root, o := load(t, "modal")
	out := Render(root, o)
	if !out.Modal || !strings.HasPrefix(out.Text, `A dialog is open ("Cookie consent"). Only the dialog is listed; close or answer it first.`) {
		t.Fatalf("not a modal outline:\n%s", out.Text)
	}
	if len(out.Items) != 3 || strings.Contains(out.Text, "navigation") || strings.Contains(out.Text, "Imprint") {
		t.Errorf("the page shows through the dialog:\n%s", out.Text)
	}
	// find looks at the whole page, dialog or not.
	o.Find = "imprint"
	if f := Render(root, o); len(f.Items) != 1 || f.Modal {
		t.Errorf("find under a dialog: %+v", f)
	}
}

func TestFindListsWithoutFolding(t *testing.T) {
	root, o := load(t, "archive")
	o.Find = "HONEY"
	out := Render(root, o)
	if len(out.Items) != 1 || out.Items[0].Kind != "link" || !strings.Contains(out.Items[0].Name, "honey shop") {
		t.Errorf("find honey: %+v\n%s", out.Items, out.Text)
	}
	o.Find = "council notes"
	o.Max = 60
	out = Render(root, o)
	if len(out.Items) != 60 || out.Skipped != 149-60 || strings.Contains(out.Text, "links:") {
		t.Errorf("find with many hits: %d items, %d skipped", len(out.Items), out.Skipped)
	}
}

func TestMaskedAndFileFields(t *testing.T) {
	root, o := load(t, "login")
	out := Render(root, o)
	// The DOM says it is a password field: said, so that it is found without a label.
	if !strings.Contains(out.Text, `textbox "Password" (password) (filled, hidden)`) || !strings.Contains(out.Text, `textbox "User name" = "ada"`) {
		t.Errorf("login outline:\n%s", out.Text)
	}
	// Also without the DOM's word for it: Chromium reports bullets, and
	// the field is not called a password field then.
	o.Masked = nil
	if out = Render(root, o); !strings.Contains(out.Text, `textbox "Password" (filled, hidden)`) || strings.Contains(out.Text, "(password)") {
		t.Errorf("bullets were printed:\n%s", out.Text)
	}
	root, o = load(t, "upload")
	if out = Render(root, o); !strings.Contains(out.Text, `file "Document" (no file chosen)`) {
		t.Errorf("upload outline:\n%s", out.Text)
	}
}

func TestNumbersAreStable(t *testing.T) {
	root, o := load(t, "form")
	next, seen := 0, map[Ref]int{}
	o.Number = func(r Ref) int {
		if seen[r] == 0 {
			next++
			seen[r] = next
		}
		return seen[r]
	}
	o.Find = "send"
	first := Render(root, o) // find numbers two elements first
	o.Find = ""
	a, b := Render(root, o), Render(root, o)
	if a.Text != b.Text {
		t.Error("two outlines of the same tree differ")
	}
	for _, it := range first.Items {
		if got, ok := a.Item(it.Num); !ok || got.Target != it.Target {
			t.Errorf("[%d] meant %v, now %v", it.Num, it.Target, got.Target)
		}
	}
}

func TestFormScope(t *testing.T) {
	root, o := load(t, "controlled")
	out := Render(root, o)
	var city, gift Ref
	for _, it := range out.Items {
		switch it.Name {
		case "City":
			city = it.Target
		case "Gift wrap":
			gift = it.Target
		}
	}
	scope := Render(FormScope(root, []Ref{city, gift}), Options{NoModal: true, Number: o.Number})
	if !strings.Contains(scope.Text, `button "Save order"`) || strings.Contains(scope.Text, "navigation") || strings.Contains(scope.Text, "footer") {
		t.Errorf("the scope of a form without <form>:\n%s", scope.Text)
	}
	if got := FormScope(root, []Ref{{Session: "nope", Backend: 1}}); got != root {
		t.Error("unknown elements must fall back on the whole page")
	}
}

func TestMatchLabel(t *testing.T) {
	items := []Item{{1, "link", "Home", Ref{}}, {7, "textbox", "Name", Ref{}}, {8, "textbox", "Email address", Ref{}},
		{9, "textbox", "Code", Ref{}}, {10, "textbox", "Code", Ref{}}, {11, "button", "Send message", Ref{}},
		{12, "checkbox", "Send me a copy", Ref{}}, {13, "textbox", "Message", Ref{}}, {14, "button", "", Ref{}}}
	for _, tc := range []struct {
		want  string
		kinds []string
		num   int
		amb   int
	}{
		{"Name", nil, 7, 0},
		{"  name  ", nil, 7, 0},       // case and space
		{"NAME:", nil, 7, 0},          // a trailing colon
		{`"Name *"`, nil, 7, 0},       // quotes and the required mark
		{"email", nil, 8, 0},          // a unique prefix
		{"address", nil, 8, 0},        // a unique part
		{"the Name field", nil, 7, 0}, // the label inside what was said
		{"Send me a", nil, 12, 0},     // a unique prefix among two "Send…"
		{"Send me", nil, 0, 2},        // "Send message" starts so too
		{"Send", nil, 0, 2},           // not unique: candidates
		{"Code", nil, 0, 2},           // two of the same
		{"Send", Fillable, 12, 0},     // only one of them can be filled
		{"Message", nil, 13, 0},       // exact wins over "Send message"
		{"Postcode", nil, 0, 0},       // nothing: note that "Code" is not taken for it
		{"", nil, 0, 0},
	} {
		it, several := MatchLabel(items, tc.want, tc.kinds...)
		if it.Num != tc.num || len(several) != tc.amb {
			t.Errorf("%q: got [%d] and %d candidates, want [%d] and %d", tc.want, it.Num, len(several), tc.num, tc.amb)
		}
	}
	if c := Candidates(items[3:5]); c != `[9] textbox "Code", [10] textbox "Code"` {
		t.Errorf("candidates: %s", c)
	}
}

func TestParseNum(t *testing.T) {
	for v, want := range map[any]int{float64(7): 7, "7": 7, "[7]": 7, " [12] ": 12, "7.": 7, "(3)": 3,
		"Name": 0, "": 0, float64(0): 0, float64(1.5): 0, "-2": 0, "7 days": 0} {
		if n, ok := ParseNum(v); n != want || ok != (want != 0) {
			t.Errorf("ParseNum(%v) = %d, %v; want %d", v, n, ok, want)
		}
	}
	if _, ok := ParseNum(nil); ok {
		t.Error("nil is not a number")
	}
}

// A text field without an accessible name is named with what the page
// calls it (Options.Hints); a named field keeps its name, and a field
// with neither stays unlabelled.
func TestHintsNameUnlabelledFields(t *testing.T) {
	root, o := load(t, "login")
	user := fieldNamed(root, "User name")
	pass := fieldNamed(root, "Password")
	if user == nil || pass == nil {
		t.Fatal("the login page has no user name and password fields")
	}
	user.Name, pass.Name = "", ""
	o.Hints = map[Ref]string{user.Ref: "username", pass.Ref: "password"}
	out := Render(root, o)
	for _, want := range []string{`textbox "username" = "ada"`, `textbox "password" (password) (filled, hidden)`} {
		if !strings.Contains(out.Text, want) {
			t.Errorf("the outline lacks %q:\n%s", want, out.Text)
		}
	}
	// Nothing the page calls it: unlabelled, but a password field is still said to be one.
	o.Hints = nil
	if out = Render(root, o); !strings.Contains(out.Text, `textbox (no label) = "ada"`) || !strings.Contains(out.Text, `textbox (no label) (password)`) {
		t.Errorf("without hints:\n%s", out.Text)
	}
	// A field with a name of its own is not renamed.
	root, o = load(t, "login")
	o.Hints = map[Ref]string{fieldNamed(root, "User name").Ref: "uname"}
	if out = Render(root, o); !strings.Contains(out.Text, `textbox "User name" = "ada"`) || strings.Contains(out.Text, `"uname"`) {
		t.Errorf("a named field was renamed:\n%s", out.Text)
	}
}

func TestRolelessClickablesUseNamesAndKeepNativeControls(t *testing.T) {
	root := &Node{Children: []*Node{
		{Role: "generic", Ref: Ref{Backend: 1}, Children: []*Node{{Role: "StaticText", Name: "Expand details"}}},
		{Role: "generic", Ref: Ref{Backend: 2}, Value: "value only"},
		{Role: "generic", Ref: Ref{Backend: 3}, Name: "Hidden action", Ignored: true},
		{Role: "generic", Ref: Ref{Backend: 4}, Name: "Outer action",
			Children: []*Node{{Role: "button", Ref: Ref{Backend: 5}, Name: "Print index"}}},
		{Role: "generic", Ref: Ref{Backend: 6}, Name: "Named action"},
		{Role: "generic", Ref: Ref{Backend: 7}, Name: "Plain label"},
	}}
	targets := map[Ref]bool{{Backend: 1}: true, {Backend: 2}: true, {Backend: 3}: true,
		{Backend: 4}: true, {Backend: 5}: true, {Backend: 6}: true}
	out := Render(root, Options{Clickable: targets})
	if len(out.Items) != 3 {
		t.Fatalf("outline listed the wrong elements:\n%s", out.Text)
	}
	for i, want := range []struct {
		kind, name string
		id         int64
	}{{"clickable", "Expand details", 1}, {"button", "Print index", 5}, {"clickable", "Named action", 6}} {
		if got := out.Items[i]; got.Kind != want.kind || got.Name != want.name || got.Target.Backend != want.id {
			t.Errorf("item %d: %+v, want %+v", i, got, want)
		}
	}
}

// fieldNamed finds the first text field with that name (a label node
// carries the same name and comes first).
func fieldNamed(n *Node, name string) *Node {
	if n == nil {
		return nil
	}
	if n.Name == name && kinds[n.Role] == "textbox" {
		return n
	}
	for _, c := range n.Children {
		if f := fieldNamed(c, name); f != nil {
			return f
		}
	}
	return nil
}
