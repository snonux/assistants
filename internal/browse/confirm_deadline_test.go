package browse

import (
	"context"
	"fmt"
	"math/rand/v2"
	"runtime"
	"sync"
	"testing"
	"time"
)

// An answer that arrives at the very moment a question's time is up is
// never lost. The server must not say ok to a yes and then end the
// question as expired, with the form unsent: a yes it accepted is kept,
// and one that comes too late is refused (ErrNoConfirmation).
func TestAnswerAtTheDeadlineIsKept(t *testing.T) {
	c := NewConfirms()
	// Many answers aimed at the deadline itself, a little before or after
	// it at random, eight at a time.
	const runs, workers = 3200, 8
	results := make(chan [2]bool, runs)
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		chat := fmt.Sprintf("c%d", w)
		go func() {
			defer wg.Done()
			for n := 0; n < runs/workers; n++ {
				// A chat may have only a few questions open at once: each worker has its own.
				caller := &Caller{BotID: "b", ChatID: chat}
				var mu sync.Mutex
				var id string
				caller.Note = func(typ string, f map[string]any) {
					if typ == "browser_confirm" {
						mu.Lock()
						id = f["id"].(string)
						mu.Unlock()
					}
				}
				done := make(chan string, 1)
				over := make(chan struct{})
				go func() {
					done <- c.Ask(context.Background(), caller, &Pending{Kind: "submit", Text: "t"}, 2*time.Millisecond)
				}()
				known := ""
				for known == "" {
					if mu.TryLock() {
						known = id
						mu.Unlock()
					}
					select {
					case <-over:
						known = "refused"
					default:
						runtime.Gosched()
					}
				}
				if known == "refused" {
					results <- [2]bool{false, <-done == AnswerNo}
					continue
				}
				time.Sleep(2*time.Millisecond + time.Duration(time.Duration(rand.IntN(600_000)-300_000)))
				err := c.Answer("b", chat, id, true)
				got := <-done
				// true: the outcome matched what the API said (kept, or too late).
				results <- [2]bool{err == nil, (err == nil && got == AnswerYes) || (err != nil && got == AnswerExpired)}
			}
		}()
	}
	wg.Wait()
	close(results)
	accepted, refused, broken := 0, 0, 0
	for r := range results {
		if r[0] {
			accepted++
		} else {
			refused++
		}
		if !r[1] {
			broken++
		}
	}
	t.Logf("%d answers in time, %d too late, %d lost", accepted, refused, broken)
	if accepted == 0 || refused == 0 {
		t.Fatalf("the run did not reach both sides of the deadline: %d in time, %d late", accepted, refused)
	}
	if broken > 0 {
		t.Fatalf("%d of %d answers at the deadline were lost: accepted by the API and ended otherwise", broken, runs)
	}
}
