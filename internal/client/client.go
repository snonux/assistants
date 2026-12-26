// Package client is the Go client of the assistants API. The terminal
// client uses it, and so do the end-to-end tests.
package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"git.buetow.org/assistants/internal/bots"
	"git.buetow.org/assistants/internal/sessions"
)

// Client talks to one server.
type Client struct {
	OnConflict func(int)
	warned     sync.Once
	URL        string // e.g. https://assistants.example.org
	Token      string // the app token
	// BasicUser and BasicPass are for a reverse proxy that asks for
	// basic auth in front of the server.
	BasicUser, BasicPass string
	HTTP                 *http.Client
	// mu guards Token once requests are running: the chat screen signs
	// in again (SetToken) while its background requests go on.
	mu sync.RWMutex
}

// SetToken replaces the password, for every request from now on.
func (c *Client) SetToken(token string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.Token = token
}

// token reads the password under the lock.
func (c *Client) token() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.Token
}

// New returns a client with a default HTTP client.
func New(url, token string) *Client {
	return &Client{URL: strings.TrimRight(url, "/"), Token: token, HTTP: &http.Client{Timeout: 2 * time.Minute}}
}

// header returns the credentials. The token travels in its own header
// so that Authorization stays free for the proxy's basic auth.
func (c *Client) header() http.Header {
	h := http.Header{}
	h.Set("X-Assistants-Token", c.token())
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
	return c.doContext(context.Background(), method, path, body, contentType, out)
}
func (c *Client) doContext(ctx context.Context, method, path string, body io.Reader, contentType string, out any) error {
	req, err := http.NewRequestWithContext(ctx, method, c.URL+path, body)
	if err != nil {
		return err
	}
	req.Header = c.header()
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if c.OnConflict != nil {
		req.Header.Set("X-Assistants-Sync-Notice", "1")
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if c.OnConflict != nil {
		if n, _ := strconv.Atoi(resp.Header.Get("X-Assistants-Sync-Conflicts")); n > 0 {
			c.warned.Do(func() { c.OnConflict(n) })
		}
	}
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	if resp.StatusCode >= 300 {
		return errorFrom(resp.StatusCode, data)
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

// errorFrom turns a non-2xx answer into an Error: the server's own
// words when it sent its JSON, else the body as it is (a proxy's page).
func errorFrom(status int, data []byte) *Error {
	var e struct {
		Error string `json:"error"`
		Code  string `json:"code"`
	}
	if json.Unmarshal(data, &e) != nil || e.Error == "" {
		e.Error = strings.TrimSpace(string(data))
	}
	return &Error{Status: status, Message: e.Error, Code: e.Code}
}

func (c *Client) json(method, path string, in, out any) error {
	return c.jsonContext(context.Background(), method, path, in, out)
}
func (c *Client) jsonContext(ctx context.Context, method, path string, in, out any) error {
	var body io.Reader
	contentType := ""
	if in != nil {
		data, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body, contentType = bytes.NewReader(data), "application/json"
	}
	return c.doContext(ctx, method, path, body, contentType, out)
}

// Info is the server's identity, whether it can work, and today's LLM
// usage against its limits.
type Info struct {
	SyncConflicts int    `json:"sync_conflicts"`
	SyncPeer      bool   `json:"sync_peer"`
	DevicePairing bool   `json:"device_pairing"`
	ChatImport    bool   `json:"chat_import"`
	GroupChat     bool   `json:"group_chat"`
	Events        bool   `json:"events"`      // GET /api/events
	BranchTree    bool   `json:"branch_tree"` // GET …/tree
	Name          string `json:"name"`
	API           int    `json:"api"`
	Version       string `json:"version"`
	// Ready is false until the starter bot exists. A pointer: a server
	// too old to say so is taken as ready.
	Ready *bool `json:"ready"`
	// Providers says which LLM providers the server has a key for. With
	// none true no bot can answer.
	Providers map[string]bool `json:"providers"`
	Usage     struct {
		Day      string `json:"day"`
		Requests int64  `json:"requests"`
		Tokens   int64  `json:"tokens"`
		// CostUSD is what the providers charged today, where they say
		// (level 2). A pointer: absent on an older server, and then
		// nothing is shown, where a 0 would claim the day was free.
		CostUSD *float64 `json:"cost_usd"`
		// Images: the pictures made today (level 3).
		Images int64 `json:"images"`
	} `json:"usage"`
	// Limits of a day; 0 means no cap.
	Limits struct {
		Requests int64   `json:"requests"`
		Tokens   int64   `json:"tokens"`
		CostUSD  float64 `json:"cost_usd"`
		Images   int64   `json:"images"` // pictures a day (level 3)
	} `json:"limits"`
	ResetsAt time.Time `json:"resets_at"`
	// Shares: public links to chats can be made on this server.
	Shares bool `json:"shares"`
	// Images says whether the server can make pictures (it has an image
	// model and the key for it), with which model, and how many of the
	// day's it has made (level 3; a server before that says nothing,
	// which reads as "not enabled").
	Images struct {
		Enabled bool   `json:"enabled"`
		Model   string `json:"model"`
		Used    int64  `json:"used"`
		Limit   int64  `json:"limit"` // 0: no cap
	} `json:"images"`
	// Temporary: a temporary chat can be made right now (level 4). While
	// it is false TemporaryReason says why, in the sentence a create
	// would be refused with; see TemporaryOff.
	Temporary       bool   `json:"temporary"`
	TemporaryReason string `json:"temporary_reason"`
	// Timezone is the IANA name of the zone the clock times of
	// schedules are meant in (level 3).
	Timezone string `json:"timezone"`
	// Browser: the server has a headless browser for the bots (level
	// 6). While it is false BrowserReason is the sentence to show
	// beside the disabled switch; see BrowserOff.
	Browser       bool   `json:"browser"`
	BrowserReason string `json:"browser_reason"`
	// Vault: the server keeps saved logins (level 6); see VaultOff.
	Vault bool `json:"vault"`
}

// Starting reports that the server said it is not ready yet.
func (i *Info) Starting() bool { return i.Ready != nil && !*i.Ready }

// NoProvider reports that the server listed its providers and has a key
// for none of them. (No list at all is an older server: not known.)
func (i *Info) NoProvider() bool {
	for _, ok := range i.Providers {
		if ok {
			return false
		}
	}
	return len(i.Providers) > 0
}

// Used is how much of the day's budget is gone, 0..1 and beyond: the
// larger of the request and the token share, as the web UI's meter. ok
// is false when the server sets no request limit (the web shows no
// meter then either).
func (i *Info) Used() (share float64, ok bool) {
	if i.Limits.Requests <= 0 {
		return 0, false
	}
	share = float64(i.Usage.Requests) / float64(i.Limits.Requests)
	if i.Limits.Tokens > 0 {
		share = max(share, float64(i.Usage.Tokens)/float64(i.Limits.Tokens))
	}
	if i.Limits.CostUSD > 0 && i.Usage.CostUSD != nil {
		// The money cap ends the day as the other two do.
		share = max(share, *i.Usage.CostUSD/i.Limits.CostUSD)
	}
	return share, true
}

// Info asks the server who it is.
func (c *Client) Info() (*Info, error) {
	var info Info
	return &info, c.json("GET", "/api/info", nil, &info)
}

// Bots lists the bots.
func (c *Client) Bots() ([]bots.Bot, error) { return c.BotsContext(context.Background()) }

func (c *Client) BotsContext(ctx context.Context) ([]bots.Bot, error) {
	var out struct {
		Bots []bots.Bot `json:"bots"`
	}
	return out.Bots, c.jsonContext(ctx, "GET", "/api/bots", nil, &out)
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

// ChatInfo is a chat as the server describes it: the session's info,
// whether the bot is answering in it right now (lists only), and what
// level 2 of the API added. Those fields are declared here, on the
// outer struct, so that they are read whether or not sessions.Info
// knows them too.
type ChatInfo struct {
	sessions.Info
	Running bool `json:"running"`
	// Unread: the newest answer is later than what was marked read.
	Unread bool `json:"unread"`
	// LastAnswer is the time of the newest assistant message; nil: none.
	LastAnswer *time.Time `json:"last_answer,omitempty"`
	// ForkedFrom is the chat this one was branched from ("": none; that
	// chat may be gone).
	ForkedFrom string `json:"forked_from,omitempty"`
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
	return c.MessagesContext(context.Background(), botID, chatID)
}

func (c *Client) MessagesContext(ctx context.Context, botID, chatID string) (*sessions.Session, error) {
	var out sessions.Session
	return &out, c.jsonContext(ctx, "GET", "/api/bots/"+botID+"/chats/"+chatID+"/messages", nil, &out)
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
	// Where it is hosted, in the server's words (0.5.0 on; see host.go
	// for Where and WhereShort, which every list shows).
	Host        Host   `json:"host"`
	Hosted      string `json:"hosted"`
	HostedShort string `json:"hosted_short"`
	Available   bool   `json:"available"` // the server has a key for the provider
	Reason      string `json:"reason"`
	// ContextWindow is how many tokens the model takes; 0: not known.
	ContextWindow int64 `json:"context_window"`
	// WebBuiltin: the model searches the web by itself.
	WebBuiltin bool `json:"web_builtin"`
}

// Flags describes a model the way the web UI's model list does: "sees
// images" or "text only", then "web built in" and "simulated".
func (m Model) Flags() string {
	flags := []string{"text only"}
	if m.Vision {
		flags[0] = "sees images"
	}
	if m.WebBuiltin {
		flags = append(flags, "web built in")
	}
	if m.Simulated {
		flags = append(flags, "simulated")
	}
	return strings.Join(flags, ", ")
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
	up, err := c.UploadFile(file)
	if err != nil {
		return "", err
	}
	return up.ID, nil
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

type ShellResult struct {
	Output    string `json:"output"`
	ExitCode  int    `json:"exitCode"`
	Truncated bool   `json:"truncated"`
	Cancelled bool   `json:"cancelled"`
}

// UserShell runs a command of the user in the bot's container. The chat's
// clients hear of it as a "user_shell" event with this id.
func (c *Client) UserShell(ctx context.Context, bot, chat, id, command string) (ShellResult, error) {
	var result ShellResult
	body, _ := json.Marshal(map[string]string{"command": command, "client_id": id})
	err := c.doContext(ctx, "POST", chatPath(bot, chat)+"/shell", bytes.NewReader(body), "application/json", &result)
	return result, err
}
