package outline

import (
	"fmt"
	"strings"
)

// Options are the reduction rules' knobs and what the caller knows about
// the page beyond its accessibility tree.
type Options struct {
	Max      int    // numbered elements at most (default 80)
	NameMax  int    // characters of a name (default 70)
	ListMax  int    // links shown of a navigation/footer list (default 6)
	RunMax   int    // links shown of a long run of links outside nav (default 40)
	HeadMax  int    // headings at most (default 30)
	MaxChars int    // size of the rendered text at most (default 7000, about 1.75k tokens)
	Find     string // only elements whose name contains this (no folding)
	NoModal  bool   // do not let a modal dialog hide the rest (find, a form's scope)
	// Masked elements never show their value: password inputs and fields
	// a secret was typed into. Files are <input type=file> elements,
	// which the accessibility tree shows as plain buttons.
	Masked map[Ref]bool
	Files  map[Ref]bool
	// Hints name text fields whose accessible name is empty: what the page
	// itself calls the field (its name or id attribute). A field is named
	// only by this when nothing else names it.
	Hints map[Ref]string
	// Clickable targets are nodes Chromium reports as rendered and clickable.
	Clickable map[Ref]bool
	// Number gives an element its number; the same element must get the
	// same number for as long as its document lives.
	Number func(Ref) int
}

func (o *Options) defaults() {
	def := func(p *int, v int) {
		if *p == 0 {
			*p = v
		}
	}
	def(&o.Max, 80)
	def(&o.NameMax, 70)
	def(&o.ListMax, 6)
	def(&o.RunMax, 40)
	def(&o.HeadMax, 30)
	def(&o.MaxChars, 7000)
	if o.Number == nil {
		seen, next := map[Ref]int{}, 0
		o.Number = func(r Ref) int {
			if seen[r] == 0 {
				next++
				seen[r] = next
			}
			return seen[r]
		}
	}
}

// Item is one numbered element of an outline.
type Item struct {
	Num        int
	Kind, Name string
	Target     Ref
}

// Outline is what a model sees of a page: headings and the elements it
// can act on, each with a number.
type Outline struct {
	Text    string
	Items   []Item
	Modal   bool
	Skipped int // elements left out by the caps
}

// Item returns the listed element with that number.
func (o *Outline) Item(num int) (Item, bool) {
	for _, it := range o.Items {
		if it.Num == num {
			return it, true
		}
	}
	return Item{}, false
}

type line struct {
	kind, name, extra string // kind: h1..h3, note, or an element kind
	node              *Node
	zone              string // "", nav, footer, side
	main              bool   // inside the main landmark
}

// kinds maps accessibility roles to the few element kinds a model is
// told about.
var kinds = map[string]string{
	"link": "link", "button": "button", "textbox": "textbox", "searchbox": "textbox",
	"combobox": "select", "listbox": "select", "checkbox": "checkbox", "switch": "checkbox",
	"radio": "radio", "slider": "slider", "spinbutton": "textbox", "menuitem": "menuitem",
	"menuitemcheckbox": "menuitem", "menuitemradio": "menuitem", "tab": "tab",
	"textField": "textbox", "TextField": "textbox",
}

// Fillable are the kinds `fill` may target.
var Fillable = []string{"textbox", "select", "checkbox", "radio", "slider", "file"}

// collector flattens the tree into lines, in document order, and notes
// for each the landmark it sits in.
type collector struct {
	o   *Options
	out []line
}

func (c *collector) walk(n *Node, zone string, main bool) {
	if n == nil {
		return
	}
	if !n.Ignored {
		switch n.Role {
		case "navigation":
			zone = "nav"
		case "contentinfo":
			zone = "footer"
		case "complementary":
			zone = "side"
		case "main":
			main = true
		case "heading":
			c.heading(n, zone, main) // a heading may wrap a link: walk on
		case "alert", "status":
			if t := TextOf(n, 200); t != "" {
				c.out = append(c.out, line{kind: "note", name: t, zone: zone, main: main})
			}
		}
		if c.element(n, zone, main) {
			return // its children are its own text
		}
	}
	for _, ch := range n.Children {
		c.walk(ch, zone, main)
	}
}

func (c *collector) heading(n *Node, zone string, main bool) {
	if n.Name == "" {
		return
	}
	lv := n.Props["level"]
	if lv == "" || lv > "3" {
		lv = "3"
	}
	c.out = append(c.out, line{kind: "h" + lv, name: n.Name, zone: zone, main: main})
}

// element adds the line of an interactive node and reports whether the
// walk stops below it.
func (c *collector) element(n *Node, zone string, main bool) bool {
	k, ok := kinds[n.Role]
	if n.Props["hidden"] == "true" {
		return false
	}
	name := n.Name
	if !ok {
		name = c.clickLabel(n)
		if name == "" {
			return false
		}
		k = "clickable"
	}
	if c.o.Files[n.Ref] {
		k = "file"
	}
	// A page that puts its labels as loose text beside the fields (not
	// linked to them) leaves the fields unnamed here. What the page calls
	// the field is then the only name a model can match (fill by label,
	// the sign-in action), and better than none.
	if name == "" && k == "textbox" {
		name = c.o.Hints[n.Ref]
	}
	l := line{kind: k, name: name, node: n, zone: zone, main: main}
	l.extra = describe(k, n, c.o.Masked[n.Ref])
	c.out = append(c.out, l)
	return k == "select" || k == "textbox" || k == "button" || k == "link" || k == "file" || k == "clickable"
}

// clickLabel uses accessibility text for a role-less click target.
// Containers of other controls keep those controls addressable.
func (c *collector) clickLabel(n *Node) string {
	if !c.o.Clickable[n.Ref] || (n.Role != "" && n.Role != "generic") || hasControl(n, c.o.Clickable, n) {
		return ""
	}
	if n.Name != "" {
		return n.Name
	}
	return TextOf(n, c.o.NameMax)
}

func hasControl(n *Node, clickable map[Ref]bool, root *Node) bool {
	if editable := n.Props["editable"]; editable != "" && editable != "false" {
		return true
	}
	if _, interactive := kinds[n.Role]; !n.Ignored && n != root && (interactive || clickable[n.Ref]) {
		return true
	}
	for _, child := range n.Children {
		if hasControl(child, clickable, root) {
			return true
		}
	}
	return false
}

// allBullets tells a password field by what Chromium puts in its
// accessible value: bullets. It backs up the Masked set for fields that
// set could not find (inside shadow roots).
func allBullets(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r != '•' && r != '●' && r != '*' {
			return false
		}
	}
	return true
}

func describeText(n *Node, masked bool) []string {
	var parts []string
	switch {
	case n.Value == "":
		parts = append(parts, "(empty)")
	case masked || allBullets(n.Value):
		// A hidden value is never printed, also not after the page
		// turned the field into a plain one ("show password").
		parts = append(parts, "(filled, hidden)")
	default:
		parts = append(parts, fmt.Sprintf("= %q", Clip(n.Value, 60)))
	}
	if n.Props["multiline"] == "true" {
		parts = append(parts, "(multi-line)")
	}
	return parts
}

func describeSelect(n *Node) []string {
	var parts, opts []string
	sel := n.Value
	var walk func(*Node)
	walk = func(c *Node) {
		if c.Role == "option" && c.Name != "" {
			opts = append(opts, c.Name)
			if c.Props["selected"] == "true" && sel == "" {
				sel = c.Name
			}
		}
		for _, cc := range c.Children {
			walk(cc)
		}
	}
	walk(n)
	if sel != "" {
		parts = append(parts, fmt.Sprintf("= %q", Clip(sel, 40)))
	}
	if len(opts) > 0 {
		more := ""
		if len(opts) > 8 {
			more = fmt.Sprintf(", +%d more", len(opts)-8)
			opts = opts[:8]
		}
		parts = append(parts, "options: "+strings.Join(opts, ", ")+more)
	}
	return parts
}

// describe adds state: value, options, checked, disabled, required.
func describe(kind string, n *Node, masked bool) string {
	var parts []string
	switch kind {
	case "textbox", "slider":
		// A password field has the same role as a text field in what
		// Chromium reports. Said here, it can be found without a label:
		// by a model, and by the sign-in action of the server.
		if masked {
			parts = append(parts, "(password)")
		}
		parts = append(parts, describeText(n, masked)...)
	case "select":
		parts = describeSelect(n)
	case "file":
		if n.Value == "" || strings.HasPrefix(strings.ToLower(n.Value), "no file") {
			parts = append(parts, "(no file chosen)")
		} else {
			parts = append(parts, fmt.Sprintf("= %q", Clip(n.Value, 60)))
		}
	case "checkbox", "radio":
		if n.Props["checked"] == "true" {
			parts = append(parts, "(checked)")
		} else {
			parts = append(parts, "(not checked)")
		}
	case "tab":
		if n.Props["selected"] == "true" {
			parts = append(parts, "(selected)")
		}
	}
	for _, p := range []string{"disabled", "required", "expanded"} {
		if n.Props[p] == "true" {
			parts = append(parts, "("+p+")")
		}
	}
	return strings.Join(parts, " ")
}

// findModal returns an open modal dialog, if any.
func findModal(n *Node) *Node {
	if n == nil {
		return nil
	}
	if !n.Ignored && (n.Role == "dialog" || n.Role == "alertdialog") && n.Props["modal"] == "true" {
		return n
	}
	for _, c := range n.Children {
		if m := findModal(c); m != nil {
			return m
		}
	}
	return nil
}

// Render makes the reduced outline of a tree:
//   - an open modal dialog hides the rest of the page (it is all a user
//     could act on), and its text is shown;
//   - headings (to level 3) and interactive elements only, in order;
//   - links in navigation, footer and sidebar landmarks, and runs of
//     more than RunMax links, are folded to one line with the first few;
//   - nameless links, repeats of the same link and skip links are dropped;
//   - at most Max numbered elements, a third of them before the main
//     landmark, and at most MaxChars of text; the rest is counted and
//     reachable with Find.
func Render(root *Node, o Options) *Outline {
	o.defaults()
	res := &Outline{}
	var sb strings.Builder
	if m := findModal(root); m != nil && o.Find == "" && !o.NoModal {
		res.Modal = true
		root = m
		fmt.Fprintf(&sb, "A dialog is open (%q). Only the dialog is listed; close or answer it first.\n", Clip(m.Name, 60))
		if t := TextOf(m, 300); t != "" {
			fmt.Fprintf(&sb, "Dialog text: %s\n", t)
		}
	}
	c := &collector{o: &o}
	c.walk(root, "", false)
	r := &renderer{o: o, res: res, sb: &sb, lines: prune(c.out, o)}
	r.run()
	res.Text = sb.String()
	return res
}

// foldable kinds are folded into one line inside navigation, footer
// and sidebar landmarks.
func foldable(l line) bool {
	return l.node != nil && (l.kind == "link" || l.kind == "button" || l.kind == "tab" || l.kind == "menuitem")
}

// noiseLink is a nameless link, a repeat, or a skip link for screen
// readers.
func noiseLink(l line, seen map[string]bool) bool {
	low := strings.ToLower(l.name)
	if l.name == "" || seen[l.kind+l.name] || strings.HasPrefix(low, "skip ") || strings.HasPrefix(low, "jump to ") {
		return true
	}
	seen[l.kind+l.name] = true
	return false
}

// prune drops nameless and repeated links, a heading that only repeats
// the link it wraps, headings past HeadMax, and applies Find.
func prune(in []line, o Options) []line {
	var out []line
	seen := map[string]bool{}
	find := strings.ToLower(o.Find)
	heads := 0
	for i, l := range in {
		if (l.kind == "link" || (l.zone != "" && l.kind == "button")) && noiseLink(l, seen) {
			continue
		}
		if l.node == nil && l.kind != "note" {
			if l.zone != "" && find == "" {
				continue // headings inside navigation: noise
			}
			if i+1 < len(in) && in[i+1].kind == "link" && in[i+1].name != "" && strings.Contains(l.name, in[i+1].name) {
				continue // the link line says it
			}
			heads++
			if heads > o.HeadMax {
				continue
			}
		}
		if find != "" && (l.node == nil || !strings.Contains(strings.ToLower(l.name+" "+l.extra), find)) {
			continue
		}
		out = append(out, l)
	}
	return out
}

type renderer struct {
	o      Options
	res    *Outline
	sb     *strings.Builder
	lines  []line
	budget int
}

func (r *renderer) emit(l line) string {
	n := r.o.Number(l.node.Ref)
	r.res.Items = append(r.res.Items, Item{Num: n, Kind: l.kind, Name: l.name, Target: l.node.Ref})
	return fmt.Sprintf("[%d]", n)
}

// full says that this element is past a cap: Max in all, a third of
// Max before the main landmark (so that a huge page header cannot use
// up the outline before the content starts), or the text size.
func (r *renderer) full(l line) bool {
	return len(r.res.Items) >= r.o.Max || (!l.main && len(r.res.Items) >= r.budget) || r.sb.Len() >= r.o.MaxChars
}

func (r *renderer) run() {
	r.budget = r.o.Max
	for _, l := range r.lines {
		if l.main {
			r.budget = r.o.Max / 3
			break
		}
	}
	for i := 0; i < len(r.lines); i++ {
		l := r.lines[i]
		if l.node == nil {
			r.plain(l)
			continue
		}
		if j, limit := r.runEnd(i); limit > 0 && r.o.Find == "" {
			r.folded(r.lines[i:j], limit, l.zone)
			i = j - 1
			continue
		}
		r.element(l)
	}
	if r.res.Skipped > 0 {
		fmt.Fprintf(r.sb, "(%d more elements not listed; use action \"find\" with a word to list matching ones)\n", r.res.Skipped)
	}
}

func (r *renderer) plain(l line) {
	if r.sb.Len() >= r.o.MaxChars {
		return
	}
	if l.kind == "note" {
		fmt.Fprintf(r.sb, "note: %s\n", l.name)
		return
	}
	fmt.Fprintf(r.sb, "%s %s\n", strings.Repeat("#", int(l.kind[1]-'0')), Clip(l.name, r.o.NameMax))
}

// runEnd finds the run that starts at i (everything foldable in one
// landmark, or a row of plain links) and how many of it to show; 0
// means: not a run to fold.
func (r *renderer) runEnd(i int) (end, limit int) {
	l, j := r.lines[i], i
	if l.zone != "" && foldable(l) {
		for j < len(r.lines) && r.lines[j].zone == l.zone && foldable(r.lines[j]) {
			j++
		}
	} else if l.kind == "link" {
		for j < len(r.lines) && r.lines[j].kind == "link" && r.lines[j].zone == "" {
			j++
		}
	}
	if l.zone != "" && j-i > 2 {
		return j, r.o.ListMax
	}
	if l.zone == "" && j-i > r.o.RunMax {
		return j, r.o.RunMax
	}
	return j, 0
}

func (r *renderer) folded(run []line, limit int, zone string) {
	label := map[string]string{"nav": "navigation", "footer": "footer", "side": "sidebar", "": "links"}[zone]
	var parts []string
	for k, rl := range run {
		if k >= limit || r.full(rl) {
			r.res.Skipped += len(run) - k
			if k == 0 {
				return // no room for any of it: the count at the end says so
			}
			parts = append(parts, fmt.Sprintf("+%d more", len(run)-k))
			break
		}
		parts = append(parts, r.emit(rl)+" "+Clip(rl.name, 40))
	}
	fmt.Fprintf(r.sb, "%s: %s\n", label, strings.Join(parts, " | "))
}

func (r *renderer) element(l line) {
	if r.full(l) {
		r.res.Skipped++
		return
	}
	name := fmt.Sprintf("%q", Clip(l.name, r.o.NameMax))
	if l.name == "" {
		name = "(no label)"
	}
	fmt.Fprintf(r.sb, "%s %s %s", r.emit(l), l.kind, name)
	if l.extra != "" {
		r.sb.WriteString(" " + l.extra)
	}
	r.sb.WriteString("\n")
}
