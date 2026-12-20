package browser

import (
	"testing"
	"time"
)

func TestOptionsSubmitWithBodyAsksForConfirmation(t *testing.T) {
	m, site := shared(t)
	c := newChat(t, m)
	c.open(site.A + "/")
	tab := m.chats[c.id].tab
	tab.arm()
	evalJS(t, c, `void fetch("/api/order", {method: "OPTIONS", body: "weekly=true"}).catch(() => {})`)

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if h := tab.takeHold(); h != nil {
			requests := h.conf.Requests
			if len(requests) != 1 || requests[0].Method != "OPTIONS" || requests[0].Path != "/api/order" {
				t.Fatalf("unexpected confirmation: %+v", requests)
			}
			tab.answerHold(h.token, false)
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("OPTIONS submit did not ask for confirmation")
}
