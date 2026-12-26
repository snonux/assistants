// Package pirpc is a client for `pi --mode rpc`: JSON records, one per
// line, commands on pi's stdin and responses and events on its stdout.
//
// The client does not start pi. It works on any pair of byte streams, so
// the same code drives a local child process, the runner's socket, and
// the recorded transcript in the tests.
package pirpc

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"sync"
	"sync/atomic"
)

// MaxRecord caps one record. A pasted photo arrives as base64 inside a
// single line, far past bufio.Scanner's 64 KB default, so the reader has
// no fixed line buffer; this cap only stops a broken peer from filling
// memory.
const MaxRecord = 64 << 20

// ErrClosed is returned for calls on a client whose stream has ended.
var ErrClosed = errors.New("pirpc: connection closed")

// Record is one line from pi, kept as raw JSON plus the fields needed to
// route it.
type Record struct {
	Type string          // "response", an event name, "extension_ui_request", ...
	ID   string          // command id of a response; request id of a UI request
	Raw  json.RawMessage // the whole line
}

// Response is pi's answer to one command.
type Response struct {
	Command string          `json:"command"`
	Success bool            `json:"success"`
	Error   string          `json:"error"`
	Data    json.RawMessage `json:"data"`
}

// Err turns an unsuccessful response into an error.
func (r *Response) Err() error {
	if r.Success {
		return nil
	}
	return fmt.Errorf("pi: %s: %s", r.Command, r.Error)
}

// Client sends commands and delivers everything that is not a response
// to the event handler.
type Client struct {
	observe func(string)
	w       io.Writer
	wmu     sync.Mutex
	nextID  atomic.Int64
	mu      sync.Mutex
	pending map[string]call
	done    chan struct{}
	err     error
}

// call is a command that waits for its response. note, when set, hears
// the response on the reader goroutine, before any later event.
type call struct {
	ch   chan *Response
	note func(*Response)
}

// New starts reading r. onEvent is called from the single reader
// goroutine, in order, for every record that is not a command response;
// it must not block for long, because pi stalls when nobody reads its
// stdout. onEvent is called a last time with a nil record when the stream
// ends.
func New(r io.Reader, w io.Writer, onEvent func(*Record)) *Client {
	return NewObserved(r, w, nil, onEvent)
}

// NewObserved reports RPC boundaries without exposing either payload.
func NewObserved(r io.Reader, w io.Writer, observe func(string), onEvent func(*Record)) *Client {
	c := &Client{observe: observe, w: w, pending: map[string]call{}, done: make(chan struct{})}
	go c.read(r, onEvent)
	return c
}

// Done is closed when pi's output has ended.
func (c *Client) Done() <-chan struct{} { return c.done }

// Err is the reason the stream ended, once Done is closed.
func (c *Client) Err() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.err
}

func (c *Client) read(r io.Reader, onEvent func(*Record)) {
	br := bufio.NewReaderSize(r, 64<<10)
	var err error
	for {
		var line []byte
		line, err = readRecord(br)
		if err != nil {
			break
		}
		if len(line) == 0 {
			continue
		}
		c.dispatch(line, onEvent)
	}
	c.finish(err)
	onEvent(nil)
}

// readRecord reads up to the next LF and strips it and an optional CR.
// LF is the only record boundary: U+2028 and U+2029 are valid inside
// JSON strings, and ReadSlice does not treat them as line ends.
func readRecord(br *bufio.Reader) ([]byte, error) {
	var line []byte
	for {
		part, err := br.ReadSlice('\n')
		line = append(line, part...)
		if len(line) > MaxRecord {
			return nil, fmt.Errorf("pirpc: record longer than %d bytes", MaxRecord)
		}
		if err == bufio.ErrBufferFull {
			continue
		}
		if err != nil {
			return nil, err
		}
		break
	}
	line = line[:len(line)-1]
	if n := len(line); n > 0 && line[n-1] == '\r' {
		line = line[:n-1]
	}
	return line, nil
}

func (c *Client) dispatch(line []byte, onEvent func(*Record)) {
	var head struct {
		Type string `json:"type"`
		ID   string `json:"id"`
	}
	if json.Unmarshal(line, &head) != nil {
		return // not a protocol record; pi logs to stderr, so this is noise
	}
	rec := &Record{Type: head.Type, ID: head.ID, Raw: line}
	if head.Type != "response" {
		onEvent(rec)
		return
	}
	if c.observe != nil {
		c.observe("rpc.response")
	}
	var resp Response
	if json.Unmarshal(line, &resp) != nil {
		return
	}
	c.mu.Lock()
	waiting, ok := c.pending[head.ID]
	delete(c.pending, head.ID)
	c.mu.Unlock()
	if !ok {
		return
	}
	if waiting.note != nil {
		waiting.note(&resp)
	}
	waiting.ch <- &resp
}

// finish fails every waiting call: pi is gone and will not answer.
func (c *Client) finish(err error) {
	if err == nil || err == io.EOF {
		err = ErrClosed
	}
	c.mu.Lock()
	c.err = err
	for id, waiting := range c.pending {
		close(waiting.ch)
		delete(c.pending, id)
	}
	c.mu.Unlock()
	close(c.done)
}

// Call sends one command and waits for its response. cmd is the command
// as a map; Call adds the id. An unsuccessful response is returned as an
// error together with the response.
func (c *Client) Call(ctx context.Context, cmd map[string]any) (*Response, error) {
	return c.callNoting(ctx, cmd, nil)
}

// callNoting is Call for a caller whose state depends on the order of
// responses and events: a goroutine that waits for a response may run
// long after the events behind it were handled. note must not block.
func (c *Client) callNoting(ctx context.Context, cmd map[string]any, note func(*Response)) (*Response, error) {
	id := "a" + strconv.FormatInt(c.nextID.Add(1), 10)
	ch := make(chan *Response, 1)
	c.mu.Lock()
	if c.err != nil {
		c.mu.Unlock()
		return nil, c.err
	}
	c.pending[id] = call{ch, note}
	c.mu.Unlock()

	out := make(map[string]any, len(cmd)+1)
	for k, v := range cmd {
		out[k] = v
	}
	out["id"] = id
	if err := c.Send(out); err != nil {
		c.forget(id)
		return nil, err
	}
	select {
	case resp, ok := <-ch:
		if !ok {
			return nil, c.Err()
		}
		return resp, resp.Err()
	case <-ctx.Done():
		c.forget(id)
		return nil, ctx.Err()
	}
}

func (c *Client) forget(id string) {
	c.mu.Lock()
	delete(c.pending, id)
	c.mu.Unlock()
}

// Send writes one record without waiting for an answer. Extension UI
// responses go this way: pi does not acknowledge them.
func (c *Client) Send(record any) error {
	line, err := json.Marshal(record)
	if err != nil {
		return err
	}
	c.wmu.Lock()
	defer c.wmu.Unlock()
	if c.observe != nil {
		c.observe("rpc.send")
	}
	_, err = c.w.Write(append(line, '\n'))
	return err
}
