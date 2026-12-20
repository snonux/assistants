package runner

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"time"
)

// Client is the assistantsd side of the socket.
type Client struct {
	Socket string
}

// Proc is a running pi: write commands to it, read its output from it.
// Close ends pi's stdin, which asks pi to shut down; the runner kills it
// if it does not.
type Proc struct {
	conn *net.UnixConn
	io.Reader
	// UID is the Linux user the runner says this pi runs as; 0 when it
	// says nothing (a runner without bot users).
	UID int
}

func (p *Proc) Write(b []byte) (int, error) { return p.conn.Write(b) }

// RunsAs returns UID: the Linux user of this pi, 0 when not told.
func (p *Proc) RunsAs() int { return p.UID }

// Close closes only the write half: pi's last output and the runner's
// exit record can still be read. Kill drops the connection.
func (p *Proc) Close() error { return p.conn.CloseWrite() }

// Kill closes the connection in both directions.
func (p *Proc) Kill() error { return p.conn.Close() }

// ErrUnreachable means the runner's socket does not answer: the agent
// container is not up (yet).
var ErrUnreachable = errors.New("the runner is not reachable")

func (c *Client) dial(req *Request) (*net.UnixConn, *bufio.Reader, error) {
	conn, err := net.DialTimeout("unix", c.Socket, 5*time.Second)
	if err != nil {
		return nil, nil, fmt.Errorf("%w: %v", ErrUnreachable, err)
	}
	line, _ := json.Marshal(req)
	if _, err := conn.Write(append(line, '\n')); err != nil {
		conn.Close()
		return nil, nil, err
	}
	return conn.(*net.UnixConn), bufio.NewReader(conn), nil
}

// readReply reads the runner's one-line answer. ReadSlice, not
// ReadBytes: the runner is in the agent container, and a reply without
// an end must fail when the buffer is full instead of filling memory.
func readReply(br *bufio.Reader) (*Reply, error) {
	line, err := br.ReadSlice('\n')
	if err != nil {
		return nil, fmt.Errorf("runner: no reply: %w", err)
	}
	var r Reply
	if err := json.Unmarshal(line, &r); err != nil {
		return nil, err
	}
	if !r.OK {
		return nil, errors.New("runner: " + r.Error)
	}
	return &r, nil
}

// spawnTimeout is how long the runner may take to start pi.
const spawnTimeout = 30 * time.Second

// Spawn starts a pi process.
func (c *Client) Spawn(sp *Spawn) (*Proc, error) {
	if err := sp.Validate(); err != nil {
		return nil, err
	}
	op := "spawn"
	if sp.Group {
		op = "spawn_group"
	}
	conn, br, err := c.dial(&Request{Op: op, Spawn: sp})
	if err != nil {
		return nil, err
	}
	// A runner that takes the request and never answers must not hold
	// the caller for ever.
	_ = conn.SetReadDeadline(time.Now().Add(spawnTimeout))
	r, err := readReply(br)
	if err != nil {
		conn.Close()
		return nil, err
	}
	_ = conn.SetReadDeadline(time.Time{}) // pi's stream has no deadline
	return &Proc{conn: conn, Reader: br, UID: r.UID}, nil
}

func (c *Client) do(req *Request, body []byte) error {
	_, err := c.ask(req, body)
	return err
}

// BotUsers asks the runner whether every bot runs under a Linux user
// of its own. It is what the runner says of itself: for the operator
// to see, not a thing to rely on.
func (c *Client) BotUsers() (bool, error) {
	r, err := c.ask(&Request{Op: "info"}, nil)
	if err != nil {
		return false, err
	}
	return r.BotUsers, nil
}

func (c *Client) ask(req *Request, body []byte) (*Reply, error) {
	conn, br, err := c.dial(req)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	if body != nil {
		if _, err := io.Copy(conn, bytes.NewReader(body)); err != nil {
			return nil, err
		}
	}
	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Minute))
	return readReply(br)
}

// Write stores data at path, relative to the agent's home.
func (c *Client) Write(path string, data []byte) error {
	if data == nil {
		data = []byte{}
	}
	return c.do(&Request{Op: "write", Path: path, Size: int64(len(data))}, data)
}

// Mkdir creates a directory and its parents.
func (c *Client) Mkdir(path string) error { return c.do(&Request{Op: "mkdir", Path: path}, nil) }

// Remove deletes a file or a tree.
func (c *Client) Remove(path string) error { return c.do(&Request{Op: "remove", Path: path}, nil) }

// Rename moves a file or directory, creating the target's parents.
func (c *Client) Rename(from, to string) error {
	return c.do(&Request{Op: "rename", Path: from, To: to}, nil)
}

// Convert extracts the text of a document (PDF, docx, ...) into to.
func (c *Client) Convert(from, to string) error {
	return c.do(&Request{Op: "convert", Path: from, To: to}, nil)
}

// WipeTemp empties the scratch of the temporary chats. The server asks
// for it when it starts: it knows none of the chats whose files are
// there.
func (c *Client) WipeTemp() error { return c.do(&Request{Op: "temp_wipe"}, nil) }

// TempHome changes files in the scratch of one temporary chat; paths
// are relative to that chat's directory.
type TempHome struct {
	c    *Client
	chat string
}

// TempBegin has the runner make the scratch directory of a temporary
// chat, as its bot's: files are written there only after this.
func (c *Client) TempBegin(botID, chatID string) error {
	return c.do(&Request{Op: "temp_begin", Temp: chatID, Bot: botID}, nil)
}

// Temp returns the scratch of a temporary chat.
func (c *Client) Temp(chatID string) TempHome { return TempHome{c, chatID} }

// Write stores data at path in the chat's scratch.
func (t TempHome) Write(path string, data []byte) error {
	if data == nil {
		data = []byte{}
	}
	return t.c.do(&Request{Op: "write", Temp: t.chat, Path: path, Size: int64(len(data))}, data)
}

// Convert extracts the text of a document in the chat's scratch.
func (t TempHome) Convert(from, to string) error {
	return t.c.do(&Request{Op: "convert", Temp: t.chat, Path: from, To: to}, nil)
}

// Remove deletes the chat's scratch: its session file and its uploads.
func (t TempHome) Remove() error { return t.c.do(&Request{Op: "temp_remove", Temp: t.chat}, nil) }
