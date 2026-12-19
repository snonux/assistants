package browser

import (
	"encoding/json"
	"strings"

	"github.com/snonux/assistants/internal/browser/cdp"
	"github.com/snonux/assistants/internal/browser/outline"
)

type axValue struct {
	Value json.RawMessage `json:"value"`
}

func (v *axValue) str() string {
	if v == nil || len(v.Value) == 0 {
		return ""
	}
	var s string
	if json.Unmarshal(v.Value, &s) == nil {
		return s
	}
	return strings.Trim(string(v.Value), `"`)
}

type axNode struct {
	NodeID     string   `json:"nodeId"`
	Ignored    bool     `json:"ignored"`
	Role       *axValue `json:"role"`
	Name       *axValue `json:"name"`
	Value      *axValue `json:"value"`
	Properties []struct {
		Name  string  `json:"name"`
		Value axValue `json:"value"`
	} `json:"properties"`
	ChildIDs         []string `json:"childIds"`
	ParentID         string   `json:"parentId"`
	BackendDOMNodeID int64    `json:"backendDOMNodeId"`
}

// tree reads the accessibility tree of the whole page. A frame is its
// own tree: for an iframe node the frame id is looked up
// (DOM.describeNode) and the tree fetched either from the child session
// (cross-site, another process) or with frameId (same process).
func (t *tab) tree() (*outline.Node, error) {
	return t.frameTree(t.session, "", 0)
}

func (t *tab) frameTree(session, frameID string, depth int) (*outline.Node, error) {
	params := cdp.M{}
	if frameID != "" {
		params["frameId"] = frameID
	}
	var r struct{ Nodes []axNode }
	if err := t.call(session, "Accessibility.getFullAXTree", params, &r); err != nil {
		return nil, err
	}
	byID := map[string]*axNode{}
	for i := range r.Nodes {
		byID[r.Nodes[i].NodeID] = &r.Nodes[i]
	}
	var build func(a *axNode) *outline.Node
	build = func(a *axNode) *outline.Node {
		n := t.node(session, frameID, a)
		for _, id := range a.ChildIDs {
			if c := byID[id]; c != nil {
				n.Children = append(n.Children, build(c))
			}
		}
		if n.Role == "Iframe" && len(n.Children) == 0 && depth < 4 {
			if sub := t.childFrame(session, a.BackendDOMNodeID, depth); sub != nil {
				n.Children = []*outline.Node{sub}
			}
		}
		return n
	}
	for i := range r.Nodes {
		if r.Nodes[i].ParentID == "" {
			return build(&r.Nodes[i]), nil
		}
	}
	return &outline.Node{}, nil
}

// node converts one accessibility node and remembers the frame its
// element lives in: the secret fill decides by that frame's origin.
func (t *tab) node(session, frameID string, a *axNode) *outline.Node {
	n := &outline.Node{Role: a.Role.str(), Name: strings.TrimSpace(a.Name.str()), Value: a.Value.str(),
		Ignored: a.Ignored, Ref: outline.Ref{Session: session, Backend: a.BackendDOMNodeID}}
	for _, pr := range a.Properties {
		if n.Props == nil {
			n.Props = map[string]string{}
		}
		n.Props[pr.Name] = pr.Value.str()
	}
	if a.BackendDOMNodeID != 0 {
		t.mu.Lock()
		t.frameOf[n.Ref] = frameID
		t.mu.Unlock()
	}
	return n
}

// childFrame fetches the tree of the frame an <iframe> element holds.
func (t *tab) childFrame(session string, backend int64, depth int) *outline.Node {
	var d struct {
		Node struct {
			FrameID string `json:"frameId"`
		}
	}
	if t.call(session, "DOM.describeNode", cdp.M{"backendNodeId": backend}, &d) != nil || d.Node.FrameID == "" {
		return nil
	}
	t.mu.Lock()
	child := ""
	for s, frame := range t.children {
		if frame == d.Node.FrameID {
			child = s
		}
	}
	t.mu.Unlock()
	var sub *outline.Node
	if child != "" {
		sub, _ = t.frameTree(child, "", depth+1)
	} else {
		sub, _ = t.frameTree(session, d.Node.FrameID, depth+1)
	}
	return sub
}

// refFor gives an element its number: the same element keeps it for as
// long as the document lives, new elements get the next one.
func (t *tab) refFor(r outline.Ref) int {
	t.mu.Lock()
	defer t.mu.Unlock()
	if n, ok := t.refs[r]; ok {
		return n
	}
	t.nextRef++
	t.refs[r] = t.nextRef
	t.byRef[t.nextRef] = r
	return t.nextRef
}

// special finds the inputs the accessibility tree does not tell apart:
// password fields (their value must never be shown) and file inputs
// (which look like buttons). A password field stays masked for the
// document's life, also after the page turns it into a text field.
// Fields inside shadow roots are not found by the selector; for those
// the outline falls back on the bullets Chromium reports as the value.
func (t *tab) special() (files map[outline.Ref]bool) {
	files = map[outline.Ref]bool{}
	for _, s := range t.sessions() {
		var res struct {
			SearchID    string `json:"searchId"`
			ResultCount int    `json:"resultCount"`
		}
		if t.call(s, "DOM.getDocument", cdp.M{"depth": 0}, nil) != nil {
			continue
		}
		q := cdp.M{"query": "input[type=password], input[type=file]"}
		if t.call(s, "DOM.performSearch", q, &res) != nil || res.ResultCount == 0 {
			continue
		}
		var ids struct {
			NodeIDs []int64 `json:"nodeIds"`
		}
		t.call(s, "DOM.getSearchResults", cdp.M{"searchId": res.SearchID, "fromIndex": 0, "toIndex": min(res.ResultCount, 40)}, &ids)
		t.call(s, "DOM.discardSearchResults", cdp.M{"searchId": res.SearchID}, nil)
		for _, id := range ids.NodeIDs {
			t.classify(s, id, files)
		}
	}
	return files
}

func (t *tab) classify(session string, nodeID int64, files map[outline.Ref]bool) {
	var d struct {
		Node struct {
			BackendNodeID int64    `json:"backendNodeId"`
			Attributes    []string `json:"attributes"`
		}
	}
	if nodeID == 0 || t.call(session, "DOM.describeNode", cdp.M{"nodeId": nodeID}, &d) != nil {
		return
	}
	ref := outline.Ref{Session: session, Backend: d.Node.BackendNodeID}
	for i := 0; i+1 < len(d.Node.Attributes); i += 2 {
		if !strings.EqualFold(d.Node.Attributes[i], "type") {
			continue
		}
		switch strings.ToLower(d.Node.Attributes[i+1]) {
		case "password":
			t.mu.Lock()
			t.masked[ref] = true
			t.mu.Unlock()
		case "file":
			files[ref] = true
		}
	}
}

// render reads the page and makes its outline with the tab's numbers.
func (t *tab) render(o outline.Options) (*outline.Outline, *outline.Node, error) {
	root, err := t.tree()
	if err != nil {
		return nil, nil, err
	}
	o.Files = t.special()
	t.mu.Lock()
	o.Masked = map[outline.Ref]bool{}
	for r := range t.masked {
		o.Masked[r] = true
	}
	t.mu.Unlock()
	o.Number = t.refFor
	return outline.Render(root, o), root, nil
}
