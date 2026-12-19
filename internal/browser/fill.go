package browser

import (
	"encoding/json"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"github.com/snonux/assistants/internal/browser/cdp"
	"github.com/snonux/assistants/internal/browser/outline"
)

// fieldArg is one field to fill: how the model named it, and the value.
type fieldArg struct {
	key string
	val any // string or bool
}

const fillExample = `{"action":"fill","fields":{"Name":"Ada","Email":"ada@example.org","Send me a copy":true}}`

// normalizeFill accepts every shape the small models were seen to send
// and makes one list of it, instead of answering a slip with an error
// and costing a turn:
//
//   - fields as an object, label or number to value (the documented shape)
//   - ref and text (the documented shape for one field)
//   - fields as {"ref": "7", "text": "Ada"}
//   - fields as an array of one-key objects
//   - ref and fields together
//   - fields as a JSON string of any of these
func normalizeFill(ref any, text string, fields any) ([]fieldArg, string) {
	out := map[string]any{}
	if s, ok := fields.(string); ok && strings.TrimSpace(s) != "" {
		var parsed any
		if json.Unmarshal([]byte(s), &parsed) != nil {
			return nil, "fields must be an object. Example: " + fillExample
		}
		fields = parsed
	}
	switch f := fields.(type) {
	case map[string]any:
		addFields(out, f)
	case []any:
		for _, e := range f {
			m, ok := e.(map[string]any)
			if !ok {
				return nil, "fields must be an object. Example: " + fillExample
			}
			addFields(out, m)
		}
	}
	if ref != nil {
		key := refKey(ref)
		if _, dup := out[key]; !dup && (len(out) == 0 || text != "") {
			out[key] = text
		}
	}
	if len(out) == 0 {
		return nil, "fill needs fields. Example: " + fillExample
	}
	var list []fieldArg
	for k, v := range out {
		val, ok := fieldValue(v)
		if !ok {
			return nil, fmt.Sprintf("the value for %q must be text or true/false. Example: %s", k, fillExample)
		}
		list = append(list, fieldArg{k, val})
	}
	sort.Slice(list, func(i, j int) bool { return list[i].key < list[j].key })
	return list, ""
}

// addFields merges one object: either label-to-value pairs, or the
// {"ref": ..., "text": ...} slip, which names a single field.
func addFields(out map[string]any, m map[string]any) {
	r, hasRef := m["ref"]
	if hasRef && len(m) == 2 {
		for _, k := range []string{"text", "value"} {
			if v, ok := m[k]; ok {
				out[refKey(r)] = v
				return
			}
		}
	}
	for k, v := range m {
		out[k] = v
	}
}

func refKey(v any) string {
	if f, ok := v.(float64); ok {
		return strconv.FormatFloat(f, 'f', -1, 64)
	}
	return fmt.Sprint(v)
}

func fieldValue(v any) (any, bool) {
	switch x := v.(type) {
	case nil:
		return "", true
	case string, bool:
		return x, true
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64), true
	}
	return nil, false
}

// truthy reads a checkbox value: true, "true", "yes", "on", "checked".
func truthy(v any) bool {
	if b, ok := v.(bool); ok {
		return b
	}
	switch strings.ToLower(strings.TrimSpace(fmt.Sprint(v))) {
	case "true", "yes", "on", "checked", "1", "y":
		return true
	}
	return false
}

// elements is the fresh list for an error text.
func (t *tab) elements() string {
	o, _, err := t.render(outline.Options{})
	if err != nil {
		return "(the page could not be read)"
	}
	t.mu.Lock()
	t.last, t.found = o, nil
	t.mu.Unlock()
	return o.Text
}

// known lists the elements a label may mean: the last outline's and
// what find listed since.
func (t *tab) known() []outline.Item {
	t.mu.Lock()
	defer t.mu.Unlock()
	var items []outline.Item
	seen := map[int]bool{}
	if t.last != nil {
		for _, it := range t.last.Items {
			seen[it.Num] = true
			items = append(items, it)
		}
	}
	// An element that find listed again is one element, not two: named
	// by its label it would otherwise be ambiguous with itself.
	for _, it := range t.found {
		if !seen[it.Num] {
			seen[it.Num] = true
			items = append(items, it)
		}
	}
	return items
}

// resolve turns what the model sent as an element (7, "7", "[7]", or a
// label) into the element. On failure it returns the error text, which
// names the fix and carries the current elements.
func (t *tab) resolve(v any, kinds ...string) (outline.Item, string) {
	if v == nil || v == "" {
		return outline.Item{}, "this action needs `ref`: the number of an element from the Elements list, or its label."
	}
	if t.known() == nil {
		t.elements() // a page nobody has listed yet
	}
	if n, ok := outline.ParseNum(v); ok {
		return t.byNumber(n)
	}
	want := fmt.Sprint(v)
	it, several := outline.MatchLabel(t.known(), want, kinds...)
	if it.Num == 0 && several == nil {
		// Beyond the outline's caps: look at every element of the page.
		if all, _, err := t.render(outline.Options{Max: 2000, ListMax: 2000, RunMax: 2000, HeadMax: 1, MaxChars: 1 << 20, NoModal: true}); err == nil {
			it, several = outline.MatchLabel(all.Items, want, kinds...)
		}
	}
	switch {
	case several != nil:
		return outline.Item{}, fmt.Sprintf("several elements match %q. Use the number of the one you mean:\n%s", want, pg(outline.Candidates(several)))
	case it.Num == 0:
		return outline.Item{}, fmt.Sprintf("no element is labelled %q. The elements are:\n%s", want, pgBlock(t.elements()))
	case !t.alive(it.Target):
		return outline.Item{}, fmt.Sprintf("%q is no longer on the page (the page changed). The elements now are:\n%s", want, pgBlock(t.elements()))
	}
	return it, ""
}

// byNumber finds a numbered element. A number that is unknown, or
// whose element is gone, is stale: the answer shows the page as it is.
func (t *tab) byNumber(n int) (outline.Item, string) {
	t.mu.Lock()
	ref, ok := t.byRef[n]
	t.mu.Unlock()
	if !ok {
		return outline.Item{}, fmt.Sprintf("there is no element [%d] on this page. The elements are:\n%s", n, pgBlock(t.elements()))
	}
	if !t.alive(ref) {
		return outline.Item{}, fmt.Sprintf("element [%d] is no longer on the page (the page changed). The elements now are:\n%s", n, pgBlock(t.elements()))
	}
	for _, it := range t.known() {
		if it.Num == n {
			return it, ""
		}
	}
	// Numbered by an earlier outline and not listed in the last one.
	all, _, err := t.render(outline.Options{Max: 2000, ListMax: 2000, RunMax: 2000, MaxChars: 1 << 20, NoModal: true})
	if err == nil {
		if it, ok := all.Item(n); ok {
			return it, ""
		}
	}
	return outline.Item{}, fmt.Sprintf("element [%d] cannot be used any more. The elements now are:\n%s", n, pgBlock(t.elements()))
}

func (t *tab) clickVerb(ref any) Result {
	it, errText := t.resolve(ref)
	if errText != "" {
		return errResult("fill-failed", "%s", errText)
	}
	if it.Kind == "file" {
		return errResult("file-field", "[%d] takes a file. A file cannot be chosen by clicking: ask the user to share the file, then fill this field with the file's name.", it.Num)
	}
	_, before := t.info()
	if err := t.click(it.Target); err != nil {
		return errResult("click-failed", "could not click [%d]: %v. Use action \"outline\" to see the page as it is now.", it.Num, err)
	}
	lead := fmt.Sprintf("Clicked [%d] %s %s.", it.Num, it.Kind, pg(fmt.Sprintf("%q", it.Name)))
	if _, after := t.info(); after != before {
		lead += " A new page opened."
	}
	return t.finish(lead, viewPage)
}

// fill types into fields: all of `fields` at once, or one ref and text.
func (t *tab) fill(req Request) Result {
	args, errText := normalizeFill(req.Ref, req.Text, req.Fields)
	if errText != "" {
		return errResult("fill-failed", "%s", errText)
	}
	type target struct {
		it  outline.Item
		val any
	}
	var todo []target
	var done, bad []string
	for _, a := range args {
		it, errText := t.resolve(a.key, outline.Fillable...)
		if errText != "" {
			// One line per field: the candidates of an ambiguous label
			// follow on the same line here.
			why := strings.ReplaceAll(strings.SplitN(errText, ". The elements", 2)[0], "\n", " ")
			bad = append(bad, fmt.Sprintf("%q: %s", a.key, why))
			continue
		}
		todo = append(todo, target{it, a.val})
	}
	sort.Slice(todo, func(i, j int) bool { return todo[i].it.Num < todo[j].it.Num })
	var refs []outline.Ref
	for _, x := range todo {
		shown, err := t.set(x.it, x.val)
		if err != nil {
			bad = append(bad, fmt.Sprintf("[%d] %q: %v", x.it.Num, x.it.Name, err))
			continue
		}
		refs = append(refs, x.it.Target)
		done = append(done, fmt.Sprintf("[%d] %s %q = %s", x.it.Num, x.it.Kind, x.it.Name, shown))
	}
	return t.filledResult(done, bad, refs)
}

// filledResult reports a fill: what was typed, what was not, and only
// the form's elements, not the whole page again (the repeat was the
// main cost of form tasks in the spike).
func (t *tab) filledResult(done, bad []string, refs []outline.Ref) Result {
	var sb strings.Builder
	if len(done) > 0 {
		sb.WriteString(pg("Filled: "+strings.Join(done, "; ")+".") + "\n")
	}
	if len(bad) > 0 {
		if len(done) == 0 {
			// The daemon's own word first: the line that names the
			// fields quotes the page and stands inside the wrapper.
			sb.WriteString("Error: nothing was filled.\n")
		}
		sb.WriteString(pg("Error, NOT filled: "+strings.Join(bad, "; ")+".") + "\n")
	}
	lead := strings.TrimSpace(t.lead(strings.TrimSpace(sb.String())))
	if h := t.takeHold(); h != nil {
		return t.waiting(h, lead+"\nTyping this made the page send data. Nothing has been sent yet: the user is being asked to confirm.")
	}
	title, addr := t.info()
	hint := "Next: the form is filled but NOT sent yet. Click its button to send it."
	state := "ok"
	if len(bad) > 0 {
		hint = "Next: fill the fields that failed, using their numbers from the Elements list."
	}
	if len(done) == 0 {
		state = "error"
	}
	text := fmt.Sprintf("%s\n\n%s\n%s\n", lead, pgBlock("Elements of the form:\n"+t.formElements(refs)), hint)
	return Result{State: state, Text: text, Title: title, URL: addr}
}

// set puts one value into one element and returns how to show it.
func (t *tab) set(it outline.Item, v any) (string, error) {
	switch it.Kind {
	case "checkbox", "radio":
		on := truthy(v)
		return strconv.FormatBool(on), t.setChecked(it.Target, on)
	case "select":
		label, value, err := t.selectOption(it.Target, fmt.Sprint(v))
		if err != nil {
			return "", err
		}
		// A form sends the option's value, a script may send its label:
		// both are looked for, and both are shown as the label.
		t.remember(filledValue{label: it.Name, value: label}, filledValue{label: it.Name, value: value, show: label})
		return label, nil
	case "file":
		return t.setFile(it, fmt.Sprint(v))
	case "slider":
		return fmt.Sprint(v), t.setRange(it.Target, fmt.Sprint(v))
	case "textbox":
		text := fmt.Sprint(v)
		t.mu.Lock()
		masked := t.masked[it.Target]
		t.mu.Unlock()
		// Remembered before it is typed: a page may send it on the first
		// keystroke (search suggestions), and that request must be held.
		t.remember(filledValue{label: it.Name, value: text, masked: masked})
		if masked {
			return "(hidden)", t.typeText(it.Target, text)
		}
		return text, t.typeText(it.Target, text)
	}
	return "", fmt.Errorf("it is a %s, not a field; click it instead", it.Kind)
}

func (t *tab) setFile(it outline.Item, key string) (string, error) {
	u := t.c.files.upload(key)
	if u == nil {
		if names := t.c.files.uploadNames(); names != "" {
			return "", fmt.Errorf("there is no shared file %q; the shared files are: %s", key, names)
		}
		return "", fmt.Errorf("no file has been shared with the browser; ask the user to share the file first")
	}
	t.remember(filledValue{label: it.Name, value: u.Name, file: true})
	return u.Name, t.attach(it.Target, u.path)
}

// remember notes values for the submit hold.
func (t *tab) remember(vals ...filledValue) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, v := range vals {
		if v.value != "" {
			t.filled = append(t.filled, v)
		}
	}
	if len(t.filled) > 500 { // a long session: the oldest values go
		t.filled = t.filled[len(t.filled)-500:]
	}
}

// formElements lists the elements of the form the filled fields are
// in: the <form> element if there is one, else the smallest part of
// the page that holds them and a button.
func (t *tab) formElements(refs []outline.Ref) string {
	o, root, err := t.render(outline.Options{})
	if err != nil {
		return "(the page could not be read)"
	}
	if len(refs) == 0 || o.Modal {
		return t.keep(o)
	}
	scope := outline.FormScope(root, refs)
	if f := t.formOf(refs[0]); f != nil {
		if n := root.Find(*f); n != nil {
			scope = n
		}
	}
	so, _, err := t.renderNode(scope, outline.Options{NoModal: true})
	if err != nil || len(so.Items) == 0 {
		return t.keep(o)
	}
	// The whole page's elements stay resolvable by label; only the
	// form's are printed.
	t.keep(o)
	return so.Text
}

func (t *tab) keep(o *outline.Outline) string {
	t.mu.Lock()
	t.last, t.found = o, nil
	t.mu.Unlock()
	return o.Text
}

// renderNode outlines a part of a tree already read.
func (t *tab) renderNode(n *outline.Node, o outline.Options) (*outline.Outline, *outline.Node, error) {
	o.Files = t.special()
	t.mu.Lock()
	o.Masked = map[outline.Ref]bool{}
	for r := range t.masked {
		o.Masked[r] = true
	}
	t.mu.Unlock()
	o.Number = t.refFor
	return outline.Render(n, o), n, nil
}

// formOf finds the <form> an element belongs to, as an element ref.
func (t *tab) formOf(r outline.Ref) *outline.Ref {
	var o struct {
		Object struct {
			ObjectID string `json:"objectId"`
		}
	}
	if t.call(r.Session, "DOM.resolveNode", cdp.M{"backendNodeId": r.Backend}, &o) != nil {
		return nil
	}
	var res struct {
		Result struct {
			ObjectID string `json:"objectId"`
		}
	}
	err := t.call(r.Session, "Runtime.callFunctionOn", cdp.M{"objectId": o.Object.ObjectID,
		"functionDeclaration": "function(){return this.form || this.closest('form')}"}, &res)
	if err != nil || res.Result.ObjectID == "" {
		return nil
	}
	var d struct {
		Node struct {
			BackendNodeID int64 `json:"backendNodeId"`
		}
	}
	if t.call(r.Session, "DOM.describeNode", cdp.M{"objectId": res.Result.ObjectID}, &d) != nil || d.Node.BackendNodeID == 0 {
		return nil
	}
	return &outline.Ref{Session: r.Session, Backend: d.Node.BackendNodeID}
}

// normOrigin brings an origin to the form the browser reports:
// scheme://host[:port], lower case, default ports left out.
func normOrigin(s string) string {
	u, err := url.Parse(strings.TrimSpace(s))
	if err != nil || u.Scheme == "" || u.Host == "" {
		return ""
	}
	host := strings.ToLower(u.Host)
	if (u.Scheme == "https" && u.Port() == "443") || (u.Scheme == "http" && u.Port() == "80") {
		host = strings.ToLower(u.Hostname())
	}
	return strings.ToLower(u.Scheme) + "://" + host
}

// fillSecret types a value the caller holds (a stored password) into a
// field, under three rules:
//
//   - only if the field's frame has exactly the origin the caller
//     names, judged by the browser's own record of the frame, so that a
//     look-alike page or an embedded frame of another site gets nothing;
//   - the value appears in no result and no log: the field is masked in
//     every outline from now on, and every result text of this chat is
//     searched for the value and scrubbed;
//   - it counts as a filled value: the request that carries it is held
//     for confirmation, where it is shown masked.
//
// Not covered: a page of the right origin that itself is hostile (it
// can read its own field), and focus that a script moves between the
// origin check and the typing, which stays within the same process
// and so, with site isolation, within the same site.
func (t *tab) fillSecret(req Request) Result {
	want := normOrigin(req.Origin)
	if req.Value == "" || want == "" {
		return errResult("bad-arguments", "fill_secret needs ref, value and origin (like https://example.org).")
	}
	it, errText := t.resolve(req.Ref, "textbox")
	if errText != "" {
		return errResult("secret-refused", "NOT filled: %s", errText)
	}
	if it.Kind != "textbox" {
		return errResult("not-a-text-field", "NOT filled: [%d] is a %s, not a text field.", it.Num, it.Kind)
	}
	got, err := t.origin(it.Target)
	if err != nil || got != want {
		if err != nil {
			got = "an unknown site"
		}
		return errResult("wrong-site", "NOT filled: this field belongs to %s, but the login is for %s. Nothing was typed.", got, want)
	}
	t.mu.Lock()
	t.secrets = append(t.secrets, req.Value)
	t.masked[it.Target] = true
	t.mu.Unlock()
	t.remember(filledValue{label: it.Name, value: req.Value, masked: true})
	if err := t.typeText(it.Target, req.Value); err != nil {
		return errResult("type-failed", "NOT filled: [%d] could not be typed into (%v).", it.Num, err)
	}
	done := []string{fmt.Sprintf("[%d] %s %q = (the stored login, hidden)", it.Num, it.Kind, it.Name)}
	return t.filledResult(done, nil, []outline.Ref{it.Target})
}
