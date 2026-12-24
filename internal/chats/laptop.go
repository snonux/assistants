package chats

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"sync"
	"time"
)

// A Laptop is private to one live websocket. Requests never enter the
// broadcast stream or replay ring.
type Laptop struct {
	Out     chan<- any
	Done    <-chan struct{}
	mu      sync.Mutex
	pending map[string]chan string
}

type laptopRun struct {
	peer       *Laptop
	prompt, id string
	done       chan struct{}
	count      int
}

func newLaptopRun(peer *Laptop, prompt string) *laptopRun {
	return &laptopRun{peer: peer, prompt: prompt, id: rand.Text(), done: make(chan struct{})}
}

// laptopAllowedLocked refuses a prompt that asks for a laptop run where
// there can be none, and any prompt into a laptop run: the grant is for
// the one message its owner approved.
func (c *Chat) laptopAllowedLocked(peer *Laptop, p *expected) error {
	if peer != nil {
		select {
		case <-peer.Done:
			return errStopped
		default:
		}
		if c.Temp || c.unattended || p.id == "" || p.followUp {
			return errInvalid
		}
	}
	if c.running && (peer != nil || c.laptop != nil) {
		return errBusy
	}
	return nil
}

func (c *Chat) stopLaptopLocked() {
	if c.laptop != nil {
		close(c.laptop.done)
		c.laptop = nil
	}
}

func (c *Chat) DropLaptop(peer *Laptop) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.laptop != nil && c.laptop.peer == peer {
		c.stopLaptopLocked()
	}
}

func (c *Chat) LaptopID() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.laptop != nil {
		return c.laptop.id
	}
	return ""
}

var errLaptop = errors.New("laptop workspace unavailable")

func (c *Chat) LaptopCall(ctx context.Context, run, name string, args json.RawMessage) (string, error) {
	c.mu.Lock()
	l := c.laptop
	if l == nil || l.id != run || l.count >= 32 {
		c.mu.Unlock()
		return "", errLaptop
	}
	l.count++
	c.mu.Unlock()
	p := l.peer
	id := rand.Text()
	result := make(chan string, 1)
	p.mu.Lock()
	if p.pending == nil {
		p.pending = make(map[string]chan string)
	}
	p.pending[id] = result
	p.mu.Unlock()
	defer func() { p.mu.Lock(); delete(p.pending, id); p.mu.Unlock() }()
	rec := map[string]any{"type": "local_call", "client_id": l.prompt, "id": id, "tool": name, "args": args}
	select {
	case <-l.done:
		return "", errLaptop
	case <-p.Done:
		return "", errLaptop
	default:
	}
	select {
	case p.Out <- rec:
	default:
		return "", errLaptop
	}
	select {
	case text := <-result:
		return text, nil
	case <-time.After(30 * time.Second):
	case <-ctx.Done():
	case <-l.done:
	case <-p.Done:
	}
	return "", errLaptop
}

func (p *Laptop) Result(id, text string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if ch := p.pending[id]; ch != nil && len(text) <= 64<<10 {
		delete(p.pending, id)
		ch <- text
	}
}
