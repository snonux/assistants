package browser

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/snonux/assistants/internal/browser/cdp"
)

// popup is a window a page opened (window.open, a link with a target).
// A chat has one tab, so the window is closed; but first the daemon
// learns where it wanted to go, so that the model can be told and can
// open that address in the tab if it matters. Nothing of the window is
// ever loaded: it starts paused, and its first request is failed.
type popup struct {
	c       *chat
	p       *proc
	target  string
	session string
}

// allowPopup counts a chat's popups in the last minute against the cap.
func (m *Manager) allowPopup(c *chat) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	keep := c.popupAt[:0]
	for _, t := range c.popupAt {
		if now.Sub(t) < time.Minute {
			keep = append(keep, t)
		}
	}
	c.popupAt = append(keep, now)
	return len(c.popupAt) <= m.cfg.PopupsPerMin
}

func (m *Manager) onPopup(p *proc, c *chat, a attached) {
	pop := &popup{c: c, p: p, target: a.TargetInfo.TargetID, session: a.SessionID}
	if !m.allowPopup(c) {
		// A page that keeps opening windows: close without a word more
		// than once a minute.
		go pop.close()
		return
	}
	if u := a.TargetInfo.URL; u != "" && u != "about:blank" {
		m.popupNote(pop, u)
		go pop.close()
		return
	}
	m.mu.Lock()
	m.popups[pop.session] = pop
	m.mu.Unlock()
	go func() {
		pat := []cdp.M{{"urlPattern": "*", "requestStage": "Request"}}
		p.conn.Call(pop.session, "Fetch.enable", cdp.M{"patterns": pat}, nil)
		p.conn.Call(pop.session, "Runtime.runIfWaitingForDebugger", nil, nil)
		time.Sleep(2 * time.Second) // a window that loads nothing
		if m.dropPopup(pop) {
			m.popupNote(pop, "")
			pop.close()
		}
	}()
}

// dropPopup forgets the popup; false when it was dealt with already.
func (m *Manager) dropPopup(pop *popup) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.popups[pop.session] != pop {
		return false
	}
	delete(m.popups, pop.session)
	return true
}

func (m *Manager) onPopupEvent(pop *popup, ev cdp.Event) {
	if ev.Method != "Fetch.requestPaused" {
		return
	}
	var d struct {
		RequestID string `json:"requestId"`
		Request   struct{ URL string }
	}
	json.Unmarshal(ev.Params, &d)
	if !m.dropPopup(pop) {
		return
	}
	m.popupNote(pop, d.Request.URL)
	go func() {
		pop.p.conn.Call(pop.session, "Fetch.failRequest", cdp.M{"requestId": d.RequestID, "errorReason": "Aborted"}, nil)
		pop.close()
	}()
}

func (m *Manager) popupNote(pop *popup, url string) {
	t := pop.c.tabOf(m)
	if t == nil {
		return
	}
	if url == "" {
		t.note("The page opened a new window; new windows are not supported, so it was closed.")
		return
	}
	t.note(pg(fmt.Sprintf("The page opened a new window for %s. New windows are not supported, so it was closed; to see it, use action \"open\" with that address.", url)))
}

func (pop *popup) close() {
	pop.p.conn.CallTimeout(10*time.Second, "", "Target.closeTarget", cdp.M{"targetId": pop.target}, nil)
}
