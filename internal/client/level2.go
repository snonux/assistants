package client

import (
	"errors"
	"mime"
	"net/url"
	"path/filepath"
	"strings"
	"time"

	"git.buetow.org/assistants/internal/sessions"
)

// What level 2 of the API added (docs/API.md): fork, read marks,
// export, pictures served inline, the unread list. A client asks
// Info().Supports(2) before it uses one of them: an older server
// answers these routes with a 404 that explains nothing.

// Supports reports whether the server speaks this level of the API.
func (i *Info) Supports(level int) bool { return i != nil && i.API >= level }

// ErrTooOld is what a command says instead of calling a route the
// server does not have.
var ErrTooOld = errors.New("the server is too old for this (it needs assistants 0.4.0 or newer)")

// IsBusy reports whether err is the server's 409 "busy": the chat is
// answering, and what was asked must wait for the answer's end.
func IsBusy(err error) bool {
	var e *Error
	return errors.As(err, &e) && e.Status == 409 && e.Code != "conflict"
}

// Fork is a branch of a chat: the new chat with the history before a
// user message, and that message itself for the composer.
type Fork struct {
	Chat        ChatInfo              `json:"chat"`
	Text        string                `json:"text"`
	Attachments []sessions.Attachment `json:"attachments"`
}

// Fork branches a chat at one of the user's messages (its entry id).
// The old chat stays as it was. 409 (IsBusy) while the chat answers.
func (c *Client) Fork(botID, chatID, entry string) (*Fork, error) {
	var out Fork
	return &out, c.json("POST", chatPath(botID, chatID)+"/fork", map[string]string{"entry": entry}, &out)
}

// MarkRead says that everything in the chat up to until has been seen
// (the zero time: up to now) and returns the chat's info.
func (c *Client) MarkRead(botID, chatID string, until time.Time) (*ChatInfo, error) {
	body := map[string]string{}
	if !until.IsZero() {
		body["until"] = until.UTC().Format(time.RFC3339Nano)
	}
	var out ChatInfo
	return &out, c.json("POST", chatPath(botID, chatID)+"/read", body, &out)
}

// UnreadChat is one row of the unread list.
type UnreadChat struct {
	Bot         string     `json:"bot"`
	BotName     string     `json:"bot_name"`
	BotRole     string     `json:"bot_role"` // level 5; "" for a bot without a role
	Chat        string     `json:"chat"`
	Name        string     `json:"name"`
	LastAnswer  *time.Time `json:"last_answer,omitempty"`
	LastPreview string     `json:"last_preview"`
}

// Unread lists the unread chats of all bots, newest first.
func (c *Client) Unread() ([]UnreadChat, error) {
	var out struct {
		Chats []UnreadChat `json:"chats"`
	}
	return out.Chats, c.json("GET", "/api/unread", nil, &out)
}

// Export returns a chat as Markdown and the file name the server
// proposes for it. tools adds what the tools did.
func (c *Client) Export(botID, chatID string, tools bool) (name string, data []byte, err error) {
	return c.ExportFormat(botID, chatID, "md", tools)
}

// ExportFormat downloads a standalone chat transcript in the requested format.
func (c *Client) ExportFormat(botID, chatID, format string, tools bool) (name string, data []byte, err error) {
	path := chatPath(botID, chatID) + "/export?format=" + url.QueryEscape(format)
	if tools {
		path += "&tools=1"
	}
	hdr, data, err := c.get(path)
	if err != nil {
		return "", nil, err
	}
	return SafeFileName(dispositionName(hdr.Get("Content-Disposition")), "chat."+format), data, nil
}

// imageExts are the picture types the server serves inline, with the
// extension a file of that type is written with. The extension comes
// from this table and never from a name the bot chose, so what is
// handed to an image viewer is named as what it is.
var imageExts = map[string]string{"image/png": ".png", "image/jpeg": ".jpg", "image/gif": ".gif", "image/webp": ".webp"}

// InlineImage loads a picture from the agent's home. The server checks
// the content (a PNG, JPEG, GIF or WebP; anything else is 415); ext is
// the extension of the type it declared.
func (c *Client) InlineImage(path string) (data []byte, ext string, err error) {
	hdr, data, err := c.get("/api/files?path=" + url.QueryEscape(path) + "&inline=image")
	if err != nil {
		return nil, "", err
	}
	kind, _, _ := mime.ParseMediaType(hdr.Get("Content-Type"))
	ext, ok := imageExts[kind]
	if !ok {
		return nil, "", errors.New("the server did not send a picture")
	}
	return data, ext, nil
}

// get is a GET whose answer's headers matter.
func (c *Client) get(path string) (hdr interface{ Get(string) string }, body []byte, err error) {
	status, h, body, err := c.Probe(path)
	if err != nil {
		return nil, nil, err
	}
	if status >= 300 {
		return nil, nil, errorFrom(status, body)
	}
	return h, body, nil
}

func chatPath(botID, chatID string) string {
	return "/api/bots/" + url.PathEscape(botID) + "/chats/" + url.PathEscape(chatID)
}

// dispositionName is the file name of a Content-Disposition header.
func dispositionName(header string) string {
	_, params, err := mime.ParseMediaType(header)
	if err != nil {
		return ""
	}
	return params["filename"]
}

// SafeFileName makes a name that came from the server (a chat's name
// is the model's words) fit to be created in a directory of the user's:
// the last path element only, nothing a terminal would obey, no hidden
// file, and fallback when nothing is left.
func SafeFileName(name, fallback string) string {
	name = strings.ReplaceAll(Printable(name), "\\", "/")
	name = strings.TrimLeft(filepath.Base(strings.ReplaceAll(name, "\n", " ")), ".")
	name = strings.TrimSpace(strings.ReplaceAll(name, "\t", " "))
	if name == "" || name == "/" {
		return fallback
	}
	return name
}

// Share is a public, read-only snapshot of a chat or of some of its
// messages, behind a link nobody can guess.
type Share struct {
	ID   string `json:"id"`
	Path string `json:"path"` // /s/<id>
	// URL is the whole address when the server knows its public one.
	URL     string     `json:"url,omitempty"`
	Title   string     `json:"title"`
	Created time.Time  `json:"created"`
	Expires *time.Time `json:"expires,omitempty"` // nil: stays until revoked
	Bot     string     `json:"bot"`
	// BotName is the bot's name as it is now, or as it was when the
	// share was made for a bot that is gone (level 3; "" before).
	BotName  string `json:"bot_name,omitempty"`
	BotRole  string `json:"bot_role,omitempty"` // level 5
	Chat     string `json:"chat"`
	Messages int    `json:"messages"`
	Photos   bool   `json:"photos"`
}

// ShareRequest says what to share. Entries empty: the whole chat.
type ShareRequest struct {
	Bot         string   `json:"bot"`
	Chat        string   `json:"chat"`
	Entries     []string `json:"entries,omitempty"`
	Title       string   `json:"title,omitempty"`
	ExpiresDays int      `json:"expires_days,omitempty"`
	Photos      bool     `json:"photos,omitempty"`
}

// ErrSharesOff is what a command says on a server without shares.
var ErrSharesOff = errors.New("this server makes no public links (shares are off, or it is older than 0.4.0)")

// CreateShare makes a share. 409 (IsBusy) while the chat answers.
func (c *Client) CreateShare(req ShareRequest) (*Share, error) {
	var out Share
	return &out, c.json("POST", "/api/shares", req, &out)
}

// Shares lists the shares, newest first.
func (c *Client) Shares() ([]Share, error) {
	var out struct {
		Shares []Share `json:"shares"`
	}
	return out.Shares, c.json("GET", "/api/shares", nil, &out)
}

// RevokeShare removes a share: its link answers 404 from then on.
func (c *Client) RevokeShare(id string) error {
	return c.json("DELETE", "/api/shares/"+url.PathEscape(id), nil, nil)
}

// Link is the share's address: the server's own word for it when it
// knows its public address, else its path behind the address this
// client talks to. Only an http(s) address without control characters
// is passed on: the link is printed and copied.
func (s *Share) Link(serverURL string) string {
	link := s.URL
	if link == "" {
		link = strings.TrimRight(serverURL, "/") + "/" + strings.TrimLeft(s.Path, "/")
	}
	u, err := url.Parse(Printable(link))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || strings.ContainsAny(link, " \n\t") {
		return ""
	}
	return u.String()
}

// AnswerEntries picks from a chat's history the entries of one answer
// with its question: the user message and every assistant message up
// to the next user message. question is the entry id of the user
// message; "" means the last one. nil when there is no such message.
func AnswerEntries(entries []sessions.Entry, question string) []string {
	start := -1
	for i, e := range entries {
		if e.Type == "message" && sessions.Role(e.Message) == "user" && (question == "" || e.ID == question) {
			start = i
			if question != "" {
				break
			}
		}
	}
	if start < 0 {
		return nil
	}
	ids := []string{entries[start].ID}
	for _, e := range entries[start+1:] {
		role := sessions.Role(e.Message)
		if e.Type == "message" && role == "user" {
			break
		}
		if e.Type == "message" && role == "assistant" {
			ids = append(ids, e.ID)
		}
	}
	return ids
}

// QuestionOf is the entry id of the user message that the entry
// belongs to: itself for a user message, else the one before it.
func QuestionOf(entries []sessions.Entry, entry string) string {
	last := ""
	for _, e := range entries {
		if e.Type == "message" && sessions.Role(e.Message) == "user" {
			last = e.ID
		}
		if e.ID == entry {
			return last
		}
	}
	return ""
}

// UserEntries lists the entry ids of the user's messages, in order.
func UserEntries(entries []sessions.Entry) []string {
	var ids []string
	for _, e := range entries {
		if e.Type == "message" && sessions.Role(e.Message) == "user" {
			ids = append(ids, e.ID)
		}
	}
	return ids
}

func (c *Client) DeleteMessages(bot, chat string, entries []string) error {
	return c.json("POST", chatPath(bot, chat)+"/messages/delete", map[string]any{"entries": entries}, nil)
}
