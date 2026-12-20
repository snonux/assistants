package browse

import (
	"context"
	"testing"
	"time"
)

func TestApprovalPushSkipsTemporaryChats(t *testing.T) {
	registry := NewConfirms()
	calls := make(chan time.Time, 2)
	registry.Notify = func(expires time.Time) { calls <- expires }
	for _, temp := range []bool{false, true} {
		ctx, cancel := context.WithCancel(context.Background())
		caller := Caller{ChatID: "chat", BotID: "bot", Temp: temp, Note: func(kind string, _ map[string]any) {
			if kind == "browser_confirm" {
				cancel()
			}
		}}
		q := &Pending{Kind: "submit"}
		registry.Ask(ctx, &caller, q, time.Minute)
		select {
		case expiry := <-calls:
			if temp || expiry != q.Expires {
				t.Fatalf("unexpected push, temporary=%v expiry=%v", temp, expiry)
			}
		default:
			if !temp {
				t.Fatal("persistent confirmation was not announced")
			}
		}
	}
}
