// Package client is the Go client of the assistants API. The terminal
// client uses it, and so do the end-to-end tests.
package client

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/snonux/assistants/internal/bots"
	"github.com/snonux/assistants/internal/sessions"
)

// Client talks to one server.
type Client struct {
	URL   string // e.g. https://assistants.example.org
	Token string // the app token
	// BasicUser and BasicPass are for a reverse proxy that asks for
	// basic auth in front of the server.
	BasicUser, BasicPass string
	HTTP                 *http.Client
}

// New returns a client with a default HTTP client.
func New(url, token string) *Client {
	return &Client{URL: strings.TrimRight(url, "/"), Token: token, HTTP: &http.Client{Timeout: 2 * time.Minute}}
}

// header returns the credentials. The token travels in its own header
// so that Authorization stays free for the proxy's basic auth.
func (c *Client) header() http.Header {
	h := http.Header{}
	h.Set("X-Assistants-Token", c.Token)
	if c.BasicUser != "" {
		req := &http.Request{Header: h}
		req.SetBasicAuth(c.BasicUser, c.BasicPass)
	}
	return h
}

// Error is a non-2xx answer.
type Error struct {
	Status  int
	Message string
	Code    string // the server's machine-readable code, e.g. "conflict"
}

func (e *Error) Error() string { return fmt.Sprintf("HTTP %d: %s", e.Status, e.Message) }

func (c *Client) do(method, path string, body io.Reader, contentType string, out any) error {
	req, err := http.NewRequest(method, c.URL+path, body)
	if err != nil {
		return err
	}
	req.Header = c.header()
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	if resp.StatusCode >= 300 {
		var e struct {
			Error string `json:"error"`
			Code  string `json:"code"`
		}
		if json.Unmarshal(data, &e) != nil || e.Error == "" {
			e.Error = strings.TrimSpace(string(data))
		}
		return &Error{Status: resp.StatusCode, Message: e.Error, Code: e.Code}
	}
	if out == nil {
		return nil
	}
	if raw, ok := out.(*[]byte); ok {
		*raw = data
		return nil
	}
	return json.Unmarshal(data, out)
}

func (c *Client) json(method, path string, in, out any) error {
	var body io.Reader
	contentType := ""
	if in != nil {
		data, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body, contentType = bytes.NewReader(data), "application/json"
	}
	return c.do(method, path, body, contentType, out)
}

// Info is the server's identity and today's LLM usage.
type Info struct {
	Name    string `json:"name"`
	API     int    `json:"api"`
	Version string `json:"version"`
	Usage   struct {
		Day      string `json:"day"`
		Requests int64  `json:"requests"`
		Tokens   int64  `json:"tokens"`
	} `json:"usage"`
}

// Info asks the server who it is.
func (c *Client) Info() (*Info, error) {
	var info Info
	return &info, c.json("GET", "/api/info", nil, &info)
}

// Bots lists the bots.
func (c *Client) Bots() ([]bots.Bot, error) {
	var out struct {
		Bots []bots.Bot `json:"bots"`
	}
	return out.Bots, c.json("GET", "/api/bots", nil, &out)
}

// Bot finds a bot by id or, case-insensitively, by name.
func (c *Client) Bot(nameOrID string) (*bots.Bot, error) {
	list, err := c.Bots()
	if err != nil {
		return nil, err
	}
	return PickBot(list, nameOrID)
}

// PickBot selects from a list by id or name; an empty selector picks
// the first (oldest) bot.
func PickBot(list []bots.Bot, nameOrID string) (*bots.Bot, error) {
	if len(list) == 0 {
		return nil, errors.New("there are no bots")
	}
	if nameOrID == "" {
		return &list[0], nil
	}
	for i := range list {
		if list[i].ID == nameOrID || strings.EqualFold(list[i].Name, nameOrID) {
			return &list[i], nil
		}
	}
	return nil, fmt.Errorf("no bot named %q", nameOrID)
}

// CreateBot makes a bot.
func (c *Client) CreateBot(b bots.Bot) (*bots.Bot, error) {
	var out bots.Bot
	return &out, c.json("POST", "/api/bots", b, &out)
}

// PatchBot changes the given fields of a bot.
func (c *Client) PatchBot(id string, fields map[string]any) (*bots.Bot, error) {
	var out bots.Bot
	return &out, c.json("PATCH", "/api/bots/"+id, fields, &out)
}

// DeleteBot moves a bot to the trash.
func (c *Client) DeleteBot(id string) error { return c.json("DELETE", "/api/bots/"+id, nil, nil) }

// ChatInfo is a chat in a list: the session's info, and whether the bot
// is answering in it right now.
type ChatInfo struct {
	sessions.Info
	Running bool `json:"running"`
}

// ChatList lists a bot's chats with their live state, newest first.
func (c *Client) ChatList(botID string) ([]ChatInfo, error) {
	var out struct {
		Chats []ChatInfo `json:"chats"`
	}
	return out.Chats, c.json("GET", "/api/bots/"+botID+"/chats", nil, &out)
}

// Chats lists a bot's chats, newest first.
func (c *Client) Chats(botID string) ([]sessions.Info, error) {
	var out struct {
		Chats []sessions.Info `json:"chats"`
	}
	return out.Chats, c.json("GET", "/api/bots/"+botID+"/chats", nil, &out)
}

// CreateChat starts a new chat.
func (c *Client) CreateChat(botID string) (*sessions.Info, error) {
	var out sessions.Info
	return &out, c.json("POST", "/api/bots/"+botID+"/chats", nil, &out)
}

// DeleteChat moves a chat to the trash.
func (c *Client) DeleteChat(botID, chatID string) error {
	return c.json("DELETE", "/api/bots/"+botID+"/chats/"+chatID, nil, nil)
}

// Messages returns a chat with its settled history.
func (c *Client) Messages(botID, chatID string) (*sessions.Session, error) {
	var out sessions.Session
	return &out, c.json("GET", "/api/bots/"+botID+"/chats/"+chatID+"/messages", nil, &out)
}

// MemoryFile is one file of a bot's memory.
type MemoryFile struct {
	Name    string `json:"name"`
	Content string `json:"content"`
	// Version identifies the content the server holds; send it back as
	// the precondition of a save (PutMemoryIf).
	Version string `json:"version,omitempty"`
}

// Memory returns a bot's memory files, the index first.
func (c *Client) Memory(botID string) ([]MemoryFile, error) {
	var out struct {
		Files []MemoryFile `json:"files"`
	}
	return out.Files, c.json("GET", "/api/bots/"+botID+"/memory", nil, &out)
}

// Search finds text in a bot's chats.
func (c *Client) Search(botID, query string) ([]sessions.Hit, error) {
	var out struct {
		Hits []sessions.Hit `json:"hits"`
	}
	return out.Hits, c.json("GET", "/api/bots/"+botID+"/search?q="+url.QueryEscape(query), nil, &out)
}

// Model is one entry of the model list.
type Model struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Vision    bool   `json:"vision"`
	Reasoning bool   `json:"reasoning"`
	Simulated bool   `json:"simulated"`
	Provider  string `json:"provider"`
	Available bool   `json:"available"` // the server has a key for the provider
	Reason    string `json:"reason"`
}

// Models lists the models a bot can use.
func (c *Client) Models() ([]Model, error) {
	var out struct {
		Models []Model `json:"models"`
	}
	return out.Models, c.json("GET", "/api/models", nil, &out)
}

// Upload sends a file and returns its attachment id.
func (c *Client) Upload(file string) (string, error) {
	data, err := os.ReadFile(file)
	if err != nil {
		return "", err
	}
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	part, err := mw.CreateFormFile("file", filepath.Base(file))
	if err != nil {
		return "", err
	}
	_, _ = part.Write(data)
	_ = mw.Close()
	var out struct {
		ID string `json:"id"`
	}
	return out.ID, c.do("POST", "/api/uploads", &body, mw.FormDataContentType(), &out)
}

// RestoreChat takes a deleted chat back out of the trash.
func (c *Client) RestoreChat(botID, chatID string) error {
	return c.json("POST", "/api/bots/"+botID+"/chats/"+chatID+"/restore", nil, nil)
}

// File downloads a file from the agent's home; path is relative to it.
func (c *Client) File(path string) ([]byte, error) {
	var data []byte
	return data, c.do("GET", "/api/files?path="+url.QueryEscape(path), nil, "", &data)
}
