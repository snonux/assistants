package client

import (
	"bytes"
	"errors"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"git.buetow.org/assistants/internal/bots"
)

// BotSummary is a bot as the list shows it: the profile plus what the
// bot is doing right now.
type BotSummary struct {
	bots.Bot
	Chats       int        `json:"chats"`
	Running     int        `json:"running"` // chats answering now
	LastActive  *time.Time `json:"last_active,omitempty"`
	LastPreview string     `json:"last_preview"`
	LastRole    string     `json:"last_role"`
	LastChat    string     `json:"last_chat"` // the chat to continue
	Unread      int        `json:"unread"`    // chats with an answer nobody has seen (level 2)
	// UnreadChat is the most recently active unread chat; empty when
	// there is none, and from a server that only counts them.
	UnreadChat string `json:"unread_chat"`
}

// BotList lists the bots with their live state, oldest first.
func (c *Client) BotList() ([]BotSummary, error) {
	var out struct {
		Bots []BotSummary `json:"bots"`
	}
	return out.Bots, c.json("GET", "/api/bots", nil, &out)
}

// Command is one slash command of a bot.
type Command struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Hint        string `json:"argument_hint"`
	Source      string `json:"source"` // builtin, prompt, skill, extension
}

// Commands lists a bot's slash commands, read from files on the server
// (no assistant process starts), so it is cheap enough for autocomplete.
func (c *Client) Commands(botID string) ([]Command, error) {
	var out struct {
		Commands []Command `json:"commands"`
	}
	return out.Commands, c.json("GET", "/api/bots/"+botID+"/commands", nil, &out)
}

// SetModel switches a chat's model ("provider/id"). The server answers
// 409 while the chat is answering.
func (c *Client) SetModel(botID, chatID, model string) error {
	return c.json("PUT", "/api/bots/"+botID+"/chats/"+chatID+"/model", map[string]string{"model": model}, nil)
}

// Settings are the preferences the server keeps for every client. The
// terminal client knows the editor keys; a field it does not name (the
// web UI's side panel) is neither read nor changed by it.
type Settings struct {
	EditorKeys string `json:"editor_keys,omitempty"` // standard, vi or helix
}

// Settings reads the preferences.
func (c *Client) Settings() (Settings, error) {
	var out Settings
	return out, c.json("GET", "/api/settings", nil, &out)
}

// PutSettings changes the fields that are set (the server keeps the
// others) and returns the settings as they are then.
func (c *Client) PutSettings(change Settings) (Settings, error) {
	var out Settings
	return out, c.json("PUT", "/api/settings", change, &out)
}

// RenameChat sets a chat's name.
func (c *Client) RenameChat(botID, chatID, name string) error {
	return c.json("PATCH", "/api/bots/"+botID+"/chats/"+chatID, map[string]string{"name": name}, nil)
}

// PutMemory writes one memory file; an empty topic file is deleted by
// the server.
func (c *Client) PutMemory(botID, name, content string) error {
	return c.json("PUT", "/api/bots/"+botID+"/memory", MemoryFile{Name: name, Content: content}, nil)
}

// NewMemoryFile is the precondition for a file the editor believes does
// not exist yet.
const NewMemoryFile = "new"

// IsConflict reports whether err is the server's 409 "conflict": the
// file changed since it was loaded, and nothing was written.
func IsConflict(err error) bool {
	var e *Error
	return errors.As(err, &e) && e.Status == 409
}

// PutMemoryIf writes one memory file only if it still has the version
// the caller loaded (or does not exist, for NewMemoryFile). The bot
// writes these files too; on a change the server answers 409 and
// IsConflict(err) is true. It returns the new version.
func (c *Client) PutMemoryIf(botID, name, content, ifVersion string) (string, error) {
	body := struct {
		Name    string `json:"name"`
		Content string `json:"content"`
		If      string `json:"if"`
	}{name, content, ifVersion}
	var out struct {
		Version string `json:"version"`
	}
	err := c.json("PUT", "/api/bots/"+botID+"/memory", body, &out)
	return out.Version, err
}

// Upload is the server's description of an uploaded file.
type Upload struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Kind string `json:"kind"` // image, text, document, file
	Mime string `json:"mime"`
	Size int64  `json:"size"`
	// Extracted is set for a document: whether its text could be read
	// (false is usually a scan, and the bot gets nothing from it).
	Extracted *bool `json:"extracted,omitempty"`
}

// NoText reports a document the server could not get any text out of.
func (u *Upload) NoText() bool { return u.Extracted != nil && !*u.Extracted }

// MaxUpload is the server's limit for one upload (docs/API.md).
const MaxUpload = 25 << 20

// ErrTooLarge is a file over MaxUpload: refused here, before 25 MB and
// more travel to a server that will only answer 413.
var ErrTooLarge = errors.New("larger than 25 MB")

// UploadBytes sends data as a file called name. `git diff | assistants
// ask "…"` uses it for the piped text.
func (c *Client) UploadBytes(name string, data []byte) (*Upload, error) {
	return c.UploadBytesFor("", name, data)
}

// UploadBytesFor is UploadBytes for a temporary chat ("": an ordinary
// upload); see UploadFileFor.
func (c *Client) UploadBytesFor(chatID, name string, data []byte) (*Upload, error) {
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	part, err := mw.CreateFormFile("file", name)
	if err != nil {
		return nil, err
	}
	_, _ = part.Write(data)
	_ = mw.Close()
	var out Upload
	return &out, c.do("POST", uploadPath(chatID), &body, mw.FormDataContentType(), &out)
}

// UploadFile is Upload that returns everything the server says. A file
// over the limit is not read at all; a large photo is scaled down first
// (ShrinkImage), as the web UI does.
func (c *Client) UploadFile(path string) (*Upload, error) { return c.UploadFileFor("", path) }

// Probe makes one unauthenticated-or-authenticated GET and returns the
// raw answer without turning a 4xx into an error. `assistants login`
// uses it to tell the reverse proxy's 401 (a WWW-Authenticate header,
// no JSON) from the app's own 401.
func (c *Client) Probe(path string) (status int, header http.Header, body []byte, err error) {
	req, err := http.NewRequest("GET", c.URL+path, nil)
	if err != nil {
		return 0, nil, nil, err
	}
	req.Header = c.header()
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return 0, nil, nil, err
	}
	defer resp.Body.Close()
	buf := new(bytes.Buffer)
	_, err = buf.ReadFrom(resp.Body)
	return resp.StatusCode, resp.Header, buf.Bytes(), err
}

func readFile(path string) ([]byte, error) { return os.ReadFile(path) }
func baseName(path string) string          { return filepath.Base(path) }
