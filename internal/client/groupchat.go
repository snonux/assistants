package client

import (
	"net/http"
	"time"
)

type GroupChat struct {
	Participants []GroupParticipant `json:"participants"`
	Messages     []GroupMessage     `json:"messages"`
	// Settings is nil from a server that has none for the room.
	Settings *GroupSettings `json:"settings,omitempty"`
	Running  bool           `json:"running"`
	Off      string         `json:"off,omitempty"`
	Error    string         `json:"error,omitempty"`
}

type GroupParticipant struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Handle string `json:"handle"`
	Muted  bool   `json:"muted,omitempty"`
}

// GroupSettings is how the bots behave in the room (docs/API.md).
type GroupSettings struct {
	Enabled        bool     `json:"enabled"`
	ReplyChance    int      `json:"reply_chance"`
	FollowupChance int      `json:"followup_chance"`
	MaxReplies     int      `json:"max_replies"`
	Handoffs       bool     `json:"handoffs"`
	ReplyLength    string   `json:"reply_length"`
	Muted          []string `json:"muted"`
}

type GroupMessage struct {
	ID    string    `json:"id"`
	BotID string    `json:"bot_id,omitempty"`
	Name  string    `json:"name"`
	Text  string    `json:"text"`
	At    time.Time `json:"at"`
}

// ChangeGroupChat sets the named fields of the settings; the others stay.
func (c *Client) ChangeGroupChat(fields map[string]any) (*GroupSettings, error) {
	var out GroupSettings
	err := c.json(http.MethodPatch, "/api/group-chat/settings", fields, &out)
	return &out, err
}

// GroupChatOff says why there is no group chat to open, "" when there
// is one (or the server has not said yet).
func (i *Info) GroupChatOff() string {
	if i == nil || i.GroupChat {
		return ""
	}
	return "This server has no group chat."
}

func (c *Client) GroupChat() (*GroupChat, error) {
	var out GroupChat
	err := c.json(http.MethodGet, "/api/group-chat", nil, &out)
	return &out, err
}

func (c *Client) SendGroupChat(id, text string) error {
	return c.json(http.MethodPost, "/api/group-chat", map[string]string{"id": id, "text": text}, nil)
}
