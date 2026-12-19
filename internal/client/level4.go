package client

import (
	"errors"
	"net/url"
	"os"
	"time"
)

// What level 4 of the API added (docs/API.md, "Temporary chats"): a
// chat that is not kept. It is made on the server at once, reached by
// its id only, takes its files with ?chat=, says on its stream when it
// will end and that it has ended. A client asks Info().Supports(4)
// first: an older server would make an ordinary chat that is kept.

// ErrTooOld4 is ErrTooOld for what came with level 4.
var ErrTooOld4 = errors.New("the server is too old for this (it needs assistants 0.4.2 or newer)")

// TemporaryEnded is the sentence for a temporary chat that is gone
// where the server gave none (an old 404, a dropped connection).
const TemporaryEnded = "This temporary chat has ended."

// CreateTemporaryChat makes a temporary chat: the info has Temporary
// and Expires. It is refused with 403 temporary_off (the server makes
// none right now) or 429 temporary_limit (too many are open); the
// error's Message is the server's sentence, fit to show.
func (c *Client) CreateTemporaryChat(botID string) (*ChatInfo, error) {
	var out ChatInfo
	body := map[string]bool{"temporary": true}
	return &out, c.json("POST", "/api/bots/"+botID+"/chats", body, &out)
}

// TemporaryOff is why no temporary chat can be made right now, "" when
// one can: the server's sentence from /api/info, so that a client says
// it without asking (a create would answer 403 temporary_off with the
// same words). A level 4 server that names no reason gets a plain one.
func (i *Info) TemporaryOff() string {
	switch {
	case i == nil || i.Temporary:
		return ""
	case i.TemporaryReason != "":
		return i.TemporaryReason
	}
	return "This server makes no temporary chats right now."
}

// TemporaryChat is one open temporary chat in the list of them:
// nothing of what was said in it, and a name that is "Temporary chat"
// unless the person renamed it.
type TemporaryChat struct {
	Bot     string    `json:"bot"`
	BotName string    `json:"bot_name"`
	BotRole string    `json:"bot_role"` // level 5
	ID      string    `json:"id"`
	Name    string    `json:"name"`
	Created time.Time `json:"created"`
	Expires time.Time `json:"expires"`
	Running bool      `json:"running"`
}

// TemporaryList is the answer of GET /api/temporary: the open
// temporary chats of all bots, oldest first, and how many may be open.
type TemporaryList struct {
	Chats []TemporaryChat `json:"chats"`
	Limit int             `json:"limit"`
}

// TemporaryChats lists the open temporary chats: the way back to one
// whose id was lost (a client that died), and what 429 temporary_limit
// is answered with. Never store it: ask again.
func (c *Client) TemporaryChats() (*TemporaryList, error) {
	var out TemporaryList
	return &out, c.json("GET", "/api/temporary", nil, &out)
}

// EndTemporaryChats ends all open temporary chats and returns how many
// there were.
func (c *Client) EndTemporaryChats() (int, error) {
	var out struct {
		Ended int `json:"ended"`
	}
	return out.Ended, c.json("DELETE", "/api/temporary", nil, &out)
}

// IsTemporaryEnded reports the 404 of a temporary chat that is over
// (code temporary_ended): the id was one, unlike a plain not_found. A
// client shows the end, not "this chat no longer exists".
func IsTemporaryEnded(err error) bool {
	var e *Error
	return errors.As(err, &e) && e.Code == "temporary_ended"
}

// IsTemporaryLimit reports 429 temporary_limit: too many temporary
// chats are open, on all bots and devices together.
func IsTemporaryLimit(err error) bool {
	var e *Error
	return errors.As(err, &e) && e.Code == "temporary_limit"
}

// uploadPath is the upload route: for a temporary chat with its id, so
// that the file is kept with the chat and removed with it.
func uploadPath(chatID string) string {
	if chatID == "" {
		return "/api/uploads"
	}
	return "/api/uploads?chat=" + url.QueryEscape(chatID)
}

// UploadFileFor is UploadFile for a temporary chat. chatID "" is an
// ordinary upload; an id that is not a live temporary chat is refused
// by the server with a 404.
func (c *Client) UploadFileFor(chatID, path string) (*Upload, error) {
	st, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if st.Size() > MaxUpload {
		return nil, ErrTooLarge
	}
	data, err := readFile(path)
	if err != nil {
		return nil, err
	}
	name, data := ShrinkImage(baseName(path), data)
	return c.UploadBytesFor(chatID, name, data)
}

// ClosedError is the server ending a chat's stream with a "closed"
// notice: Stream.Next returns it together with the record. Reason is
// lagging, deleted, expired or lost; Message is the server's sentence
// for a temporary chat that ended ("" for an ordinary chat).
type ClosedError struct {
	Reason, Message string
}

// Error is the server's sentence when it gave one, else the words this
// client always used for a closed stream.
func (e *ClosedError) Error() string {
	if e.Message != "" {
		return e.Message
	}
	return "the server closed the stream: " + e.Reason
}

// Ended reports that the chat itself is gone (not only this
// connection, as with "lagging"): there is nothing to reconnect to.
func (e *ClosedError) Ended() bool { return e.Reason != "lagging" }
