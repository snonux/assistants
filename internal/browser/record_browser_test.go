package browser

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/snonux/assistants/internal/browser/outline"
)

// recorded is the file format of outline/testdata/*.ax.json: a page's
// accessibility tree as the browser gave it, and the two sets the
// daemon adds from the DOM.
type recorded struct {
	Root   *outline.Node `json:"root"`
	Masked []outline.Ref `json:"masked,omitempty"`
	Files  []outline.Ref `json:"files,omitempty"`
}

// keepProps are the properties the outline reads; the rest (and the
// text-layout nodes) would only make the recordings large.
var keepProps = map[string]bool{"level": true, "checked": true, "selected": true, "disabled": true, "required": true,
	"expanded": true, "hidden": true, "modal": true, "multiline": true}

// slim prepares a tree for recording: sessions get stable names (the
// real ids are random), unused properties and layout nodes go.
func slim(n *outline.Node, names map[string]string) *outline.Node {
	if n.Role == "InlineTextBox" {
		return nil
	}
	out := &outline.Node{Role: n.Role, Name: n.Name, Value: n.Value, Ignored: n.Ignored, Ref: slimRef(n.Ref, names)}
	for k, v := range n.Props {
		if keepProps[k] {
			if out.Props == nil {
				out.Props = map[string]string{}
			}
			out.Props[k] = v
		}
	}
	for _, c := range n.Children {
		if sc := slim(c, names); sc != nil {
			out.Children = append(out.Children, sc)
		}
	}
	return out
}

func slimRef(r outline.Ref, names map[string]string) outline.Ref {
	if names[r.Session] == "" {
		names[r.Session] = "s" + string(rune('0'+len(names)))
	}
	return outline.Ref{Session: names[r.Session], Backend: r.Backend}
}

// TestRecordAXTrees rewrites the recordings the outline package's
// golden tests read. It runs only when asked:
//
//	BROWSER_RECORD_AX=1 go test ./internal/browser -run TestRecordAXTrees
//	go test ./internal/browser/outline -update
func TestRecordAXTrees(t *testing.T) {
	if os.Getenv("BROWSER_RECORD_AX") == "" {
		t.Skip("set BROWSER_RECORD_AX=1 to record the accessibility trees of the fixture pages again")
	}
	m, site := shared(t)
	pages := map[string]string{"form": "/form", "modal": "/article", "archive": "/archive", "portal": "/portal",
		"news": "/news", "login": "/login", "upload": "/upload", "iframe": "/iframe", "shadow": "/shadow", "controlled": "/controlled"}
	for name, path := range pages {
		c := newChat(t, m)
		c.open(site.A + path)
		if name == "login" {
			c.ok(Request{Action: "fill", Fields: map[string]any{"User name": "ada", "Password": "not-a-real-one"}})
		}
		m.mu.Lock()
		tb := m.chats[c.id].tab
		m.mu.Unlock()
		tb.begin(nil)
		root, err := tb.tree()
		if err != nil {
			t.Fatal(err)
		}
		names := map[string]string{}
		rec := recorded{Root: slim(root, names)}
		for r := range tb.special() {
			rec.Files = append(rec.Files, slimRef(r, names))
		}
		for r := range tb.masked {
			rec.Masked = append(rec.Masked, slimRef(r, names))
		}
		b, _ := json.Marshal(rec)
		if err := os.WriteFile(filepath.Join("outline", "testdata", name+".ax.json"), append(b, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}
