package browser

import (
	"git.buetow.org/assistants/internal/browser/cdp"
	"git.buetow.org/assistants/internal/browser/outline"
)

// clickables lets Chromium identify nodes with a click action, rather
// than guessing from styling or asking the page to inspect itself.
func (t *tab) clickables() map[outline.Ref]bool {
	refs := map[outline.Ref]bool{}
	for _, session := range t.sessions() {
		var snapshot struct {
			Documents []struct {
				Nodes struct {
					BackendIDs []int64               `json:"backendNodeId"`
					Clickable  struct{ Index []int } `json:"isClickable"`
				}
				Layout struct {
					NodeIndex []int
					Bounds    [][]float64
				}
			}
		}
		if t.call(session, "DOMSnapshot.captureSnapshot", cdp.M{"computedStyles": []string{}}, &snapshot) != nil {
			continue
		}
		for _, doc := range snapshot.Documents {
			rendered := map[int]bool{}
			for i, index := range doc.Layout.NodeIndex {
				if i < len(doc.Layout.Bounds) {
					if b := doc.Layout.Bounds[i]; len(b) == 4 && b[2] > 0 && b[3] > 0 {
						rendered[index] = true
					}
				}
			}
			for _, i := range doc.Nodes.Clickable.Index {
				if i >= 0 && i < len(doc.Nodes.BackendIDs) && rendered[i] {
					refs[outline.Ref{Session: session, Backend: doc.Nodes.BackendIDs[i]}] = true
				}
			}
		}
	}
	return refs
}
