// Package cdp is a minimal Chrome DevTools Protocol client over the
// --remote-debugging-pipe transport: NUL-separated JSON messages, written
// to the browser's fd 3 and read from its fd 4. No TCP port, no websocket,
// no third-party library.
package cdp

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"
)

// Event is a protocol event. SessionID is empty for browser-level events.
type Event struct {
	Method    string          `json:"method"`
	SessionID string          `json:"sessionId"`
	Params    json.RawMessage `json:"params"`
}

type message struct {
	ID        int64           `json:"id,omitempty"`
	SessionID string          `json:"sessionId,omitempty"`
	Method    string          `json:"method,omitempty"`
	Params    json.RawMessage `json:"params,omitempty"`
	Result    json.RawMessage `json:"result,omitempty"`
	Error     *Error          `json:"error,omitempty"`
}

// Error is a protocol error answer.
type Error struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (e *Error) Error() string { return fmt.Sprintf("cdp: %s (%d)", e.Message, e.Code) }

// ErrClosed is returned once the pipe is gone.
var ErrClosed = errors.New("cdp: connection closed")

// Conn multiplexes calls and events of all sessions over the one pipe.
type Conn struct {
	w       io.WriteCloser
	wmu     sync.Mutex
	mu      sync.Mutex
	next    int64
	pending map[int64]chan message
	closed  chan struct{}
	// Events are handed to one dispatcher goroutine through an unbounded
	// queue: a handler may call Call() without blocking the read loop.
	qmu     sync.Mutex
	qcond   *sync.Cond
	queue   []Event
	handler func(Event)
}

// NewConn starts the read loop. handler runs on a single goroutine, in
// order; it must not block for long (park long work in a goroutine).
func NewConn(r io.Reader, w io.WriteCloser, handler func(Event)) *Conn {
	c := &Conn{w: w, pending: map[int64]chan message{}, closed: make(chan struct{}), handler: handler}
	c.qcond = sync.NewCond(&c.qmu)
	go c.readLoop(r)
	go c.dispatchLoop()
	return c
}

func (c *Conn) readLoop(r io.Reader) {
	br := bufio.NewReaderSize(r, 1<<16)
	for {
		raw, err := br.ReadBytes(0)
		if err != nil {
			c.shutdown()
			return
		}
		var m message
		if json.Unmarshal(raw[:len(raw)-1], &m) != nil {
			continue
		}
		if m.ID != 0 {
			c.mu.Lock()
			ch := c.pending[m.ID]
			delete(c.pending, m.ID)
			c.mu.Unlock()
			if ch != nil {
				ch <- m
			}
			continue
		}
		c.qmu.Lock()
		c.queue = append(c.queue, Event{m.Method, m.SessionID, m.Params})
		c.qmu.Unlock()
		c.qcond.Signal()
	}
}

func (c *Conn) dispatchLoop() {
	for {
		c.qmu.Lock()
		for len(c.queue) == 0 {
			select {
			case <-c.closed:
				c.qmu.Unlock()
				return
			default:
			}
			c.qcond.Wait()
		}
		ev := c.queue[0]
		c.queue = c.queue[1:]
		c.qmu.Unlock()
		if c.handler != nil {
			c.handler(ev)
		}
	}
}

func (c *Conn) shutdown() {
	c.mu.Lock()
	select {
	case <-c.closed:
	default:
		close(c.closed)
	}
	c.mu.Unlock()
	// A dispatcher checking closed is still holding qmu. Wait for it
	// to park before broadcasting so it cannot miss the notification.
	c.qmu.Lock()
	c.qcond.Broadcast()
	c.qmu.Unlock()
}

// Close closes our write end; the browser exits when its pipe closes.
func (c *Conn) Close() error { return c.w.Close() }

// Done is closed when the browser's end of the pipe is gone.
func (c *Conn) Done() <-chan struct{} { return c.closed }

// Call sends one command and waits for its answer (30 s at most). out may
// be nil.
func (c *Conn) Call(session, method string, params, out any) error {
	return c.CallTimeout(30*time.Second, session, method, params, out)
}

func (c *Conn) CallTimeout(d time.Duration, session, method string, params, out any) error {
	var p json.RawMessage
	if params != nil {
		b, err := json.Marshal(params)
		if err != nil {
			return err
		}
		p = b
	}
	ch := make(chan message, 1)
	c.mu.Lock()
	c.next++
	id := c.next
	c.pending[id] = ch
	c.mu.Unlock()
	b, _ := json.Marshal(message{ID: id, SessionID: session, Method: method, Params: p})
	c.wmu.Lock()
	_, err := c.w.Write(append(b, 0))
	c.wmu.Unlock()
	if err != nil {
		return err
	}
	select {
	case m := <-ch:
		if m.Error != nil {
			return fmt.Errorf("%s: %w", method, m.Error)
		}
		if out != nil {
			return json.Unmarshal(m.Result, out)
		}
		return nil
	case <-c.closed:
		return ErrClosed
	case <-time.After(d):
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return fmt.Errorf("%s: timeout after %s", method, d)
	}
}

// M is shorthand for command parameters.
type M map[string]any
