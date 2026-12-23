// Package changes tells the clients what to load again.
//
// A chat that is open has a stream of its own. Everything else on a
// screen (the lists of bots and chats, the group room) is read with
// ordinary requests, and this hub says when one of them is out of date.
// It carries no content: a notice costs little, and what a client shows
// always comes from the same routes, however it learned of the change.
package changes

import "sync"

// Change is one thing to load again.
type Change struct {
	// What is "bots" (the list of bots), "chats" (one bot's chats, and
	// with them its line in the list of bots) or "group" (the room).
	What string `json:"what"`
	Bot  string `json:"bot,omitempty"` // with "chats"
}

// Hub hands changes to the subscribers. The zero Hub is ready, and a nil
// one swallows everything, for the parts that run without a server.
type Hub struct {
	mu   sync.Mutex
	subs map[*Sub]struct{}
}

// Sub is one client. Changes wait in a set: the same one twice is still
// one thing to load, so a client that is slow, or away for a moment,
// never falls behind by more than one of each kind.
type Sub struct {
	// Ready has a value when Take has something to give.
	Ready   chan struct{}
	hub     *Hub
	pending map[Change]bool
	order   []Change
}

// Subscribe starts to collect changes for a client.
func (h *Hub) Subscribe() *Sub {
	s := &Sub{Ready: make(chan struct{}, 1), hub: h, pending: map[Change]bool{}}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.subs == nil {
		h.subs = map[*Sub]struct{}{}
	}
	h.subs[s] = struct{}{}
	return s
}

// Close ends the subscription.
func (s *Sub) Close() {
	s.hub.mu.Lock()
	defer s.hub.mu.Unlock()
	delete(s.hub.subs, s)
}

// Take returns what has changed since the last call, oldest first.
func (s *Sub) Take() []Change {
	s.hub.mu.Lock()
	defer s.hub.mu.Unlock()
	list := s.order
	s.pending, s.order = map[Change]bool{}, nil
	return list
}

// Publish never blocks: it is called with the locks of a chat held.
func (h *Hub) Publish(c Change) {
	if h == nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for s := range h.subs {
		if s.pending[c] {
			continue
		}
		s.pending[c] = true
		s.order = append(s.order, c)
		select {
		case s.Ready <- struct{}{}:
		default: // it has been told already
		}
	}
}

// Bots, Chats and Group publish the three kinds.
func (h *Hub) Bots()            { h.Publish(Change{What: "bots"}) }
func (h *Hub) Chats(bot string) { h.Publish(Change{What: "chats", Bot: bot}) }
func (h *Hub) Group()           { h.Publish(Change{What: "group"}) }
