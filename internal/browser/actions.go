package browser

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/snonux/assistants/internal/browser/cdp"
	"github.com/snonux/assistants/internal/browser/outline"
)

// callOn runs a function with `this` bound to the element, in the
// session (frame process) that owns it.
func (t *tab) callOn(r outline.Ref, fn string, out any, args ...any) error {
	var o struct {
		Object struct {
			ObjectID string `json:"objectId"`
		}
	}
	if err := t.call(r.Session, "DOM.resolveNode", cdp.M{"backendNodeId": r.Backend}, &o); err != nil {
		return fmt.Errorf("element is gone: %w", err)
	}
	a := []cdp.M{}
	for _, v := range args {
		a = append(a, cdp.M{"value": v})
	}
	var res struct {
		Result           struct{ Value json.RawMessage }
		ExceptionDetails *struct{ Text string }
	}
	err := t.call(r.Session, "Runtime.callFunctionOn", cdp.M{"objectId": o.Object.ObjectID,
		"functionDeclaration": fn, "arguments": a, "returnByValue": true}, &res)
	if err != nil {
		return err
	}
	if res.ExceptionDetails != nil {
		return fmt.Errorf("js: %s", res.ExceptionDetails.Text)
	}
	if out != nil && len(res.Result.Value) > 0 {
		return json.Unmarshal(res.Result.Value, out)
	}
	return nil
}

// alive says that the element is still part of its document. A node
// that was removed can still be resolved (the browser keeps it while
// anything refers to it), so the question is whether it is connected.
func (t *tab) alive(r outline.Ref) bool {
	var connected bool
	return t.callOn(r, "function(){return this.isConnected}", &connected) == nil && connected
}

// center scrolls the element into view and returns the middle of its
// first quad, in the coordinates of the session's own viewport.
func (t *tab) center(r outline.Ref) (x, y float64, err error) {
	t.call(r.Session, "DOM.scrollIntoViewIfNeeded", cdp.M{"backendNodeId": r.Backend}, nil)
	var q struct{ Quads [][]float64 }
	if err = t.call(r.Session, "DOM.getContentQuads", cdp.M{"backendNodeId": r.Backend}, &q); err != nil {
		return
	}
	if len(q.Quads) == 0 || len(q.Quads[0]) < 8 {
		return 0, 0, fmt.Errorf("element has no box")
	}
	c := q.Quads[0]
	return (c[0] + c[2] + c[4] + c[6]) / 4, (c[1] + c[3] + c[5] + c[7]) / 4, nil
}

// preClick looks at what a click is about to do, and takes the target
// off a link or a form so that it opens in this tab and not in a new
// window. It reports whether the element submits a form: that click is
// held for confirmation whatever the form carries.
const preClick = `function(){
  const b = this.closest('button,input,[role=button]') || this;
  const type = (b.getAttribute && b.getAttribute('type') || '').toLowerCase();
  const f = b.form || (b.closest && b.closest('form'));
  const a = this.closest('a[target]');
  if (a) a.removeAttribute('target');
  if (f && f.getAttribute('target')) f.removeAttribute('target');
  if (b.getAttribute && b.getAttribute('formtarget')) b.removeAttribute('formtarget');
  return !!f && ((b.tagName === 'BUTTON' && (type === '' || type === 'submit')) ||
                 (b.tagName === 'INPUT' && (type === 'submit' || type === 'image')));
}`

// click presses the mouse on the element: real input events, so that
// handlers on mousedown/up and framework listeners all fire. An element
// without a box (hidden, zero-sized) gets a scripted click instead.
// The events go to the session that owns the element: for a cross-site
// iframe that is its own process, with its own coordinates.
func (t *tab) click(r outline.Ref) error {
	var submits bool
	if err := t.callOn(r, preClick, &submits); err != nil {
		return err
	}
	if submits {
		t.arm()
	}
	x, y, err := t.center(r)
	if err != nil {
		if e2 := t.callOn(r, "function(){this.click()}", nil); e2 != nil {
			return e2
		}
		t.settle(8 * time.Second)
		return nil
	}
	for _, typ := range []string{"mouseMoved", "mousePressed", "mouseReleased"} {
		m := cdp.M{"type": typ, "x": x, "y": y, "button": "left", "clickCount": 1}
		if typ == "mouseMoved" {
			m = cdp.M{"type": typ, "x": x, "y": y}
		}
		if err := t.call(r.Session, "Input.dispatchMouseEvent", m, nil); err != nil {
			return err
		}
	}
	t.settle(8 * time.Second)
	return nil
}

// typeText replaces the content of a text field the way typing does:
// focus, select all, then Input.insertText (or Backspace for an empty
// text). That raises beforeinput/input on the element with the
// browser's own value setter, which is what React-style controlled
// inputs listen for; setting .value from a script is ignored by them.
func (t *tab) typeText(r outline.Ref, text string) error {
	if err := t.call(r.Session, "DOM.focus", cdp.M{"backendNodeId": r.Backend}, nil); err != nil {
		return fmt.Errorf("cannot focus it: %w", err)
	}
	sel := `function(){ if (this.select) this.select(); else { const s=getSelection(); s.selectAllChildren(this); } }`
	if err := t.callOn(r, sel, nil); err != nil {
		return err
	}
	if text == "" {
		k := cdp.M{"key": "Backspace", "code": "Backspace", "windowsVirtualKeyCode": 8, "type": "keyDown"}
		t.call(r.Session, "Input.dispatchKeyEvent", k, nil)
		k["type"] = "keyUp"
		return t.call(r.Session, "Input.dispatchKeyEvent", k, nil)
	}
	return t.call(r.Session, "Input.insertText", cdp.M{"text": text}, nil)
}

// selectOption picks an option of a <select> by label or value and
// raises input and change, as a user's choice does. It returns the
// option's label and value: both may travel in the form.
func (t *tab) selectOption(r outline.Ref, want string) (label, value string, err error) {
	fn := `function(want){
	  if (!this.options) return {miss: 'it is not a list of options; click it instead'};
	  const w = want.trim().toLowerCase();
	  const o = [...this.options].find(o => o.label.trim().toLowerCase()===w || o.value.toLowerCase()===w)
	         || [...this.options].find(o => o.label.toLowerCase().includes(w));
	  if (!o) return {miss: 'no option "' + want + '"; options: ' + [...this.options].map(o => o.label.trim()).join(', ')};
	  this.value = o.value;
	  this.dispatchEvent(new Event('input', {bubbles:true}));
	  this.dispatchEvent(new Event('change', {bubbles:true}));
	  return {label: o.label.trim(), value: o.value};
	}`
	var res struct{ Miss, Label, Value string }
	if err := t.callOn(r, fn, &res, want); err != nil {
		return "", "", err
	}
	if res.Miss != "" {
		return "", "", fmt.Errorf("%s", res.Miss)
	}
	return res.Label, res.Value, nil
}

// setChecked brings a checkbox or radio to the wanted state by clicking
// it when it differs.
func (t *tab) setChecked(r outline.Ref, want bool) error {
	var is bool
	if err := t.callOn(r, "function(){return !!this.checked || this.getAttribute('aria-checked')==='true'}", &is); err != nil {
		return err
	}
	if is == want {
		return nil
	}
	return t.click(r)
}

// setRange sets a slider, which typing cannot.
func (t *tab) setRange(r outline.Ref, v string) error {
	fn := `function(v){ this.value = v; this.dispatchEvent(new Event('input', {bubbles:true}));
	  this.dispatchEvent(new Event('change', {bubbles:true})); }`
	return t.callOn(r, fn, nil, v)
}

// attach puts an uploaded file into a file input.
func (t *tab) attach(r outline.Ref, path string) error {
	return t.call(r.Session, "DOM.setFileInputFiles", cdp.M{"files": []string{path}, "backendNodeId": r.Backend}, nil)
}

// origin is the security origin of the frame an element's document is
// in, as the browser knows it (Page.getFrameTree), not as a script of
// the page reports it: a hostile page could answer anything.
func (t *tab) origin(r outline.Ref) (string, error) {
	t.mu.Lock()
	frame, known := t.frameOf[r]
	t.mu.Unlock()
	if !known {
		return "", fmt.Errorf("the element is not known")
	}
	var ft struct {
		FrameTree frameTree `json:"frameTree"`
	}
	if err := t.call(r.Session, "Page.getFrameTree", nil, &ft); err != nil {
		return "", err
	}
	f := ft.FrameTree.find(frame)
	if f == nil {
		return "", fmt.Errorf("the element's frame is gone")
	}
	return strings.ToLower(strings.TrimSuffix(f.Frame.SecurityOrigin, "/")), nil
}
