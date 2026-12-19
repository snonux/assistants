//go:build e2e

package e2e

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/snonux/assistants/internal/bots"
)

// A bot on a simulated Mac model answers twice in a row: the
// mac-studio-sim extension loads in the agent container, paces the first
// answer, and counts the second request as alone (the lease of the first
// was released). The leases live in the bot's own runtime directory.
func TestSimulatedMacModelAnswers(t *testing.T) {
	c := connect(t)
	models, err := c.Models()
	if err != nil {
		t.Fatal(err)
	}
	sim := ""
	for _, m := range models {
		if m.Simulated {
			sim = m.ID
			break
		}
	}
	if sim == "" {
		t.Skip("this server has no simulated Mac model")
	}
	b, err := c.CreateBot(bots.Bot{
		Name: fmt.Sprintf("e2e sim mac %d", time.Now().UnixNano()%100000), Model: sim,
		Persona: "You are a test assistant. Follow instructions exactly and answer in one short line.",
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.DeleteBot(b.ID) })
	chat, err := c.CreateChat(b.ID)
	if err != nil {
		t.Fatal(err)
	}
	for n, want := range []string{"first", "second"} {
		r := talk(t, c, b.ID, chat.ID, "Reply with exactly: "+want)
		if r.errText != "" {
			t.Fatalf("answer %d ended with an error: %s", n+1, r.errText)
		}
		if r.text == "" {
			// What the chat recorded says why the text is empty.
			if sess, err := c.Messages(b.ID, chat.ID); err == nil {
				for _, e := range sess.Entries {
					t.Logf("%s %s", e.Type, shortJSON(e.Message))
				}
			}
			t.Fatalf("answer %d is empty", n+1)
		}
		wantContains(t, fmt.Sprintf("answer %d", n+1), r.text, want)
	}
}

// shortJSON keeps the start of a recorded message: enough to see which
// model answered and what went wrong.
func shortJSON(m json.RawMessage) string {
	if len(m) > 400 {
		return string(m[:400]) + "…"
	}
	return string(m)
}
