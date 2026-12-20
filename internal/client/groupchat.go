package client

import (
	"net/http"
	"time"
)

type GroupChat struct {
	Participants []GroupParticipant `json:"participants"`
	Messages     []GroupMessage     `json:"messages"`
	Running      bool               `json:"running"`
	Off          string             `json:"off,omitempty"`
	Error        string             `json:"error,omitempty"`
}

type GroupParticipant struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Handle string `json:"handle"`
}

type GroupMessage struct {
	ID    string    `json:"id"`
	BotID string    `json:"bot_id,omitempty"`
	Name  string    `json:"name"`
	Text  string    `json:"text"`
	At    time.Time `json:"at"`
}

func (c *Client) GroupChat() (*GroupChat, error) {
	var out GroupChat
	err := c.json(http.MethodGet, "/api/group-chat", nil, &out)
	return &out, err
}

func (c *Client) SendGroupChat(id, text string) error {
	return c.json(http.MethodPost, "/api/group-chat", map[string]string{"id": id, "text": text}, nil)
}
