// Package browse is the server's side of the headless browser: it sits
// between the bots' `browser` tool and the browser daemon in its own
// pod (docs/browserd.md).
//
// The agent container is hostile and the daemon's token opens a
// browser that can type and send, so the two never meet: the tool calls
// this package on the server's loopback port with a ticket that names
// its chat, and this package calls the daemon with the token. In
// between it does what only the server can: it applies the bot's
// switches and submit policy, asks the user to confirm what a page
// wants to send, copies downloads and screenshots into the bot's home
// (through the runner), and types a saved login into a page without the
// password ever passing through the agent container.
package browse

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Result is the daemon's answer to a verb (docs/browserd.md).
type Result struct {
	State        string        `json:"state"` // ok, error, needs_confirmation
	Text         string        `json:"text"`
	Title        string        `json:"title"`
	URL          string        `json:"url"`
	Confirmation *Confirmation `json:"confirmation"`
	Downloads    []Download    `json:"downloads"`
	Screenshot   *Screenshot   `json:"screenshot"`
}

// Confirmation is a request the daemon holds until the user agreed.
// Requests is used for the sign-in grant, then scrubbed for clients.
type Confirmation struct {
	Token     string          `json:"token"`
	ExpiresIn int             `json:"expires_in_seconds"`
	Text      string          `json:"text"`
	Requests  json.RawMessage `json:"requests"`
	// NoGrant: the daemon says the login's one-request grant must not
	// cover this question (see the browser's Confirmation).
	NoGrant bool `json:"no_grant,omitempty"`
}

// heldRequest is the daemon's submit summary. Keep its protocol
// fields separate from the page text shown to the person.
type heldRequest struct {
	Origin string `json:"origin"`
	Path   string `json:"path"`
	Method string `json:"method"`
	Fields []struct {
		Label  string `json:"label"`
		Value  string `json:"value"`
		Masked bool   `json:"masked,omitempty"`
	} `json:"fields"`
	Files       []string `json:"files,omitempty"`
	OtherFields []string `json:"other_fields,omitempty"`
}

// Download is a file the browser saved, to be fetched by its handle.
type Download struct {
	Handle string `json:"handle"`
	Name   string `json:"name"`
	Size   int64  `json:"size"`
}

// Screenshot is a PNG of the page, base64.
type Screenshot struct {
	Mime string `json:"mime"`
	Data string `json:"data_base64"`
}

// Policy tells the daemon when a held request needs the user.
type Policy struct {
	Mode    string   `json:"mode"`
	Domains []string `json:"domains,omitempty"`
}

// MaxFile is the largest file copied in either direction; the daemon
// has the same cap.
const MaxFile = 50 << 20

// errDaemon is every failure to talk to the daemon. Its text is fixed:
// a transport error can quote an address or a header, and nothing of
// the daemon's whereabouts or token may end up in a tool result.
var errDaemon = errors.New("the browser is not available")

// Client talks to the browser daemon. It is the only holder of the
// daemon's token.
type Client struct {
	base  string
	token string
	http  *http.Client
}

// NewClient returns a client for the daemon at base ("http://host:8090").
func NewClient(base, token string) *Client {
	// Longer than the daemon's longest answer: a verb has 30 seconds,
	// a confirmed request a little more.
	return &Client{base: strings.TrimRight(base, "/"), token: token, http: &http.Client{Timeout: 3 * time.Minute}}
}

func (c *Client) do(ctx context.Context, method, path string, body io.Reader) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, body)
	if err != nil {
		return nil, errDaemon
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, errDaemon
	}
	return resp, nil
}

// call sends JSON and reads a JSON answer of at most max bytes.
func (c *Client) call(ctx context.Context, method, path string, in, out any, max int64) error {
	var body io.Reader
	if in != nil {
		data, err := json.Marshal(in)
		if err != nil {
			return errDaemon
		}
		body = bytes.NewReader(data)
	}
	resp, err := c.do(ctx, method, path, body)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%w (HTTP %d)", errDaemon, resp.StatusCode)
	}
	if out == nil {
		return nil
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, max)).Decode(out); err != nil {
		return errDaemon
	}
	return nil
}

// maxResult bounds a verb's answer: a screenshot as base64 and the text.
const maxResult = 32 << 20

// botPath and chatPath name a bot's browser and a chat's context in it.
// The daemon runs one Chromium per bot, so every call says whose it is.
func botPath(botID string) string { return "/v1/bots/" + url.PathEscape(botID) }

func chatPath(botID, chatID string) string {
	return botPath(botID) + "/chats/" + url.PathEscape(chatID)
}

// Act runs a verb for a chat of a bot. args is the model's own argument
// object plus what the server added.
func (c *Client) Act(ctx context.Context, botID, chatID string, args map[string]any) (*Result, error) {
	var res Result
	if err := c.call(ctx, http.MethodPost, chatPath(botID, chatID)+"/act", args, &res, maxResult); err != nil {
		return nil, err
	}
	return &res, nil
}

// Confirm answers a held request.
func (c *Client) Confirm(ctx context.Context, botID, chatID, token string, yes bool) (*Result, error) {
	answer := "no"
	if yes {
		answer = "yes"
	}
	var res Result
	err := c.call(ctx, http.MethodPost, chatPath(botID, chatID)+"/confirm", map[string]string{"token": token, "answer": answer}, &res, maxResult)
	if err != nil {
		return nil, err
	}
	return &res, nil
}

// Fetch returns a downloaded file's bytes, or an error when it is
// larger than MaxFile or gone.
func (c *Client) Fetch(ctx context.Context, botID, chatID, handle string) ([]byte, error) {
	resp, err := c.do(ctx, http.MethodGet, chatPath(botID, chatID)+"/downloads/"+url.PathEscape(handle), nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, errDaemon
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, MaxFile+1))
	if err != nil || len(data) > MaxFile {
		return nil, errors.New("the file is too large")
	}
	return data, nil
}

// Share stores a file with the chat's browser, for a page's file
// input, and returns the name the page will see.
func (c *Client) Share(ctx context.Context, botID, chatID, name string, data []byte) (string, error) {
	resp, err := c.do(ctx, http.MethodPut, chatPath(botID, chatID)+"/uploads?name="+url.QueryEscape(name), bytes.NewReader(data))
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	var up struct {
		Name string `json:"name"`
	}
	if resp.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(&up) != nil || up.Name == "" {
		return "", errDaemon
	}
	return up.Name, nil
}

// Close ends a chat's browser context: its pages, cookies and files.
func (c *Client) Close(ctx context.Context, botID, chatID string) error {
	return c.call(ctx, http.MethodDelete, chatPath(botID, chatID), nil, nil, 0)
}

// CloseBot stops a bot's Chromium with everything in it. For a bot that
// was deleted: nothing of it is to idle in the browser pod.
func (c *Client) CloseBot(ctx context.Context, botID string) error {
	return c.call(ctx, http.MethodDelete, botPath(botID), nil, nil, 0)
}

// Healthy reports whether the daemon answers and takes the token.
func (c *Client) Healthy(ctx context.Context) error {
	return c.call(ctx, http.MethodGet, "/v1/status", nil, nil, 0)
}

// botIDs reads only the part of daemon status needed to find orphans.
func (c *Client) botIDs(ctx context.Context) ([]string, error) {
	var status struct {
		Bots []struct {
			Bot string `json:"bot"`
		} `json:"bots"`
	}
	if err := c.call(ctx, http.MethodGet, "/v1/status", nil, &status, maxResult); err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(status.Bots))
	for _, bot := range status.Bots {
		ids = append(ids, bot.Bot)
	}
	return ids, nil
}
