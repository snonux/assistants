package browse

import "context"

const (
	maxBrowserCalls   = 64
	maxBrowserPending = 4 // includes the call acting on the page

	browserCallLimit = "Error: the browser tool call limit for this answer was reached. Stop using the browser and tell the user what remains."
	browserBusy      = "Error: this chat already has browser calls waiting. Let them finish before using the browser again."
	browserRunEnded  = "Error: this browser call needs an active answer."
)

func (s *session) admit(c *Caller) (<-chan struct{}, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if c.RunDone == nil {
		return nil, browserRunEnded
	}
	done := c.RunDone()
	if done == nil {
		return nil, browserRunEnded
	}
	if s.budgetRun != done {
		s.budgetRun, s.calls = done, 0
	}
	if s.calls >= maxBrowserCalls {
		return nil, browserCallLimit
	}
	if s.pending >= maxBrowserPending {
		return nil, browserBusy
	}
	s.calls++
	s.pending++
	return done, ""
}

func (s *session) release() {
	s.mu.Lock()
	s.pending--
	s.mu.Unlock()
}

func (s *session) acquire(ctx context.Context, done <-chan struct{}) bool {
	select {
	case <-ctx.Done():
		return false
	case <-done:
		return false
	case s.run <- struct{}{}:
		// If the slot and cancellation were both ready, do not forward.
		select {
		case <-ctx.Done():
		case <-done:
		default:
			return true
		}
		<-s.run
		return false
	}
}
