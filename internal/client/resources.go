package client

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/url"
	"strings"
	"time"

	"github.com/snonux/assistants/internal/bots"
)

// Resource is a skill or a prompt template: one Markdown file.
type Resource struct {
	Name    string `json:"name"`
	Content string `json:"content"`
}

// resourceKind checks the two kinds the server has, so a typo cannot
// become a request to some other route.
func resourceKind(kind string) error {
	if kind != "skills" && kind != "prompts" {
		return errors.New("kind must be skills or prompts, not " + kind)
	}
	return nil
}

// Resources lists the skills or the prompts ("skills", "prompts").
func (c *Client) Resources(kind string) ([]Resource, error) {
	if err := resourceKind(kind); err != nil {
		return nil, err
	}
	var out map[string][]Resource // {"skills":[…]} or {"prompts":[…]}
	err := c.json("GET", "/api/"+kind, nil, &out)
	return out[kind], err
}

// PutResource writes a skill or a prompt. Idle assistants restart to
// read it.
func (c *Client) PutResource(kind, name, content string) error {
	if err := resourceKind(kind); err != nil {
		return err
	}
	return c.json("PUT", "/api/"+kind+"/"+url.PathEscape(name), map[string]string{"content": content}, nil)
}

// DeleteResource removes a skill or a prompt.
func (c *Client) DeleteResource(kind, name string) error {
	if err := resourceKind(kind); err != nil {
		return err
	}
	return c.json("DELETE", "/api/"+kind+"/"+url.PathEscape(name), nil, nil)
}

// FileEntry is one row of a directory of the agent's home.
type FileEntry struct {
	Name     string    `json:"name"`
	Dir      bool      `json:"dir"`
	Size     int64     `json:"size"`
	Modified time.Time `json:"modified"`
}

// Dir is a directory listing of the agent's home.
type Dir struct {
	Path    string      `json:"path"`
	Entries []FileEntry `json:"entries"`
}

// Browse reads a path of the agent's home: a directory comes back as
// dir, a file as its bytes (dir is nil then). The route answers both
// ways; a file is always sent as an attachment, which is how the two
// are told apart (a JSON file in the home must not pass for a listing).
func (c *Client) Browse(path string) (dir *Dir, file []byte, err error) {
	status, hdr, body, err := c.Probe("/api/files?path=" + url.QueryEscape(path))
	if err != nil {
		return nil, nil, err
	}
	if status >= 300 {
		return nil, nil, errorFrom(status, body)
	}
	if strings.HasPrefix(hdr.Get("Content-Disposition"), "attachment") {
		return nil, body, nil
	}
	dir = &Dir{}
	return dir, nil, json.Unmarshal(body, dir)
}

// GetBot reads one bot's profile.
func (c *Client) GetBot(id string) (*bots.Bot, error) {
	var out bots.Bot
	return &out, c.json("GET", "/api/bots/"+id, nil, &out)
}

// DuplicateBot copies a bot's profile and picture (not its chats or its
// memory) and returns the copy.
func (c *Client) DuplicateBot(id string) (*bots.Bot, error) {
	var out bots.Bot
	return &out, c.json("POST", "/api/bots/"+id+"/duplicate", nil, &out)
}

// PutAvatar sets a bot's picture: a PNG, JPEG, GIF or WebP up to 8 MB,
// which the server stores as a 256×256 PNG.
func (c *Client) PutAvatar(id string, picture []byte) error {
	return c.do("PUT", "/api/bots/"+id+"/avatar", bytes.NewReader(picture), "application/octet-stream", nil)
}

// IsAuth reports whether err is the server refusing the password (or a
// proxy refusing its login): signing in again is the only way on.
func IsAuth(err error) bool {
	var e *Error
	if !errors.As(err, &e) || (e.Status != 401 && e.Status != 403) {
		return false
	}
	// The server shares 403 with what is no matter of the password: it
	// does not do that right now. The code tells them apart; any other
	// 403 (a proxy's, an unknown code) is still treated as the login's.
	switch e.Code {
	case "temporary_off", "shares_off", "images_off":
		return false
	}
	return true
}

// Summary is the one line a list shows for a file: the
// description of its front matter, else its first line of text.
func (r Resource) Summary() string {
	content := r.Content
	lines := strings.Split(content, "\n")
	body := lines
	if len(lines) > 0 && strings.TrimSpace(lines[0]) == "---" {
		for i, line := range lines[1:] {
			line = strings.TrimSpace(line)
			if d, ok := strings.CutPrefix(line, "description:"); ok {
				return strings.Trim(strings.TrimSpace(d), `"'`)
			}
			if line == "---" {
				body = lines[i+2:]
				break
			}
		}
	}
	for _, line := range body {
		if line = strings.TrimSpace(line); line != "" {
			return strings.TrimLeft(line, "# ")
		}
	}
	return ""
}
