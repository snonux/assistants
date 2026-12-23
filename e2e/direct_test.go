//go:build e2e

package e2e

import (
	"testing"
	"time"

	"git.buetow.org/assistants/internal/bots"
	"git.buetow.org/assistants/internal/client"
)

func TestDirectContinuation(t *testing.T) {
	c := connect(t)
	bot := newBot(t, c, "direct", false)
	x := client.Exchange{ID: bots.NewID(), Prompt: "Remember the codeword kumquat.", Answer: "The codeword is kumquat.", Model: "example/model", Sent: time.Now(), Finished: time.Now()}
	ack, err := c.Import(t.Context(), bot.ID, x)
	if err != nil {
		t.Fatal(err)
	}
	if again, err := c.Import(t.Context(), bot.ID, x); err != nil || again != ack {
		t.Fatalf("import retry: %+v %v", again, err)
	}
	r := talk(t, c, bot.ID, ack.Chat, "What is the codeword? Reply with the word alone.")
	if r.errText != "" {
		t.Fatal(r.errText)
	}
	wantContains(t, "context after import", r.text, "kumquat")
}
