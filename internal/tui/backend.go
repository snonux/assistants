package tui

import (
	"context"
	"time"

	"github.com/snonux/assistants/internal/client"
	"github.com/snonux/assistants/internal/sessions"
)

// Backend is what the TUI needs from the server. *client.Client does
// the work in production (through NewBackend); tests use a fake.
type Backend interface {
	BotList() ([]client.BotSummary, error)
	ChatList(botID string) ([]client.ChatInfo, error)
	CreateChat(botID string) (*sessions.Info, error)
	SetModel(botID, chatID, model string) error
	DeleteChat(botID, chatID string) error  // to the trash
	RestoreChat(botID, chatID string) error // out of the trash
	Commands(botID string) ([]client.Command, error)
	Models() ([]client.Model, error)
	Search(botID, query string) ([]sessions.Hit, error)
	UploadFile(path string) (*client.Upload, error)
	// Open connects to a chat's stream; since and epoch resume it.
	Open(ctx context.Context, botID, chatID string, since int64, epoch string) (Conn, error)
}

// Conn is one open chat stream. *client.Stream implements it.
type Conn interface {
	// NextIdle reads the next record, failing when nothing (not even
	// the heartbeat) arrives within the duration.
	NextIdle(idle time.Duration) (*client.Record, error)
	PromptAs(clientID, text string, attachments []string, followUp bool) (string, error)
	Abort() error
	AnswerDialog(id string, answer map[string]any) error
	Close() error
}

// apiBackend adapts the API client.
type apiBackend struct{ *client.Client }

// NewBackend wraps an API client as a Backend.
func NewBackend(c *client.Client) Backend { return apiBackend{c} }

func (b apiBackend) CreateChat(botID string) (*sessions.Info, error) {
	return b.Client.CreateChat(botID)
}

func (b apiBackend) Open(ctx context.Context, botID, chatID string, since int64, epoch string) (Conn, error) {
	s, err := b.Client.Stream(ctx, botID, chatID, since, epoch)
	if err != nil {
		return nil, err
	}
	return s, nil
}
