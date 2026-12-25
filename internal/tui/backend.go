package tui

import (
	"context"
	"time"

	"git.buetow.org/assistants/internal/bots"
	"git.buetow.org/assistants/internal/client"
	"git.buetow.org/assistants/internal/sessions"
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
	// Settings and PutSettings: the preferences kept on the server
	// (the editor keys), shared with the other clients.
	Settings() (client.Settings, error)
	PutSettings(client.Settings) (client.Settings, error)
	Search(botID, query string) ([]sessions.Hit, error)
	UploadFile(path string) (*client.Upload, error)
	// Info: whether the server can work, and today's usage and limits.
	Info() (*client.Info, error)
	RenameChat(botID, chatID, name string) error
	// The bot editor (/bot).
	CreateBot(b bots.Bot) (*bots.Bot, error)
	PatchBot(id string, fields map[string]any) (*bots.Bot, error)
	DeleteBot(id string) error
	DuplicateBot(id string) (*bots.Bot, error)
	PutAvatar(id string, picture []byte) error
	// Skills and prompts (/skills, /prompts); kind is one of the two.
	Resources(kind string) ([]client.Resource, error)
	PutResource(kind, name, content string) error
	DeleteResource(kind, name string) error
	// Browse reads the agent's home (/files): a directory or a file.
	Browse(path string) (*client.Dir, []byte, error)
	// A bot's memory files (/mem).
	Memory(botID string) ([]client.MemoryFile, error)
	PutMemoryIf(botID, name, content, ifVersion string) (string, error)
	UpdateIndex(botID string, change func(string) string) error
	// Level 2 of the API. Messages is the settled history: the entry
	// ids a fork or a share names are only there, not in the stream.
	Messages(botID, chatID string) (*sessions.Session, error)
	Fork(botID, chatID, entry string) (*client.Fork, error)
	MarkRead(botID, chatID string, until time.Time) (*client.ChatInfo, error)
	ExportFormat(botID, chatID, format string, tools bool) (name string, data []byte, err error)
	// InlineImage loads a picture a tool made; ext is the extension of
	// the type the server declared.
	InlineImage(path string) (data []byte, ext string, err error)
	CreateShare(req client.ShareRequest) (*client.Share, error)
	Shares() ([]client.Share, error)
	RevokeShare(id string) error
	// The chat with all it was branched from and all branched off it.
	Tree(botID, chatID string) ([]client.TreeChat, error)
	// Level 3 of the API: scheduled tasks (/schedules) …
	Schedules(botID string) (*client.ScheduleList, error)
	AllSchedules() (*client.ScheduleList, error)
	CreateSchedule(botID string, s client.NewSchedule) (*client.Schedule, error)
	UpdateSchedule(botID, id string, fields map[string]any) (*client.Schedule, error)
	DeleteSchedule(botID, id string) error
	RunSchedule(botID, id string) (*client.Schedule, error)
	ScheduleRuns(botID, id string) ([]client.ScheduleRun, error) // API level 5
	// … and a profile picture from a prompt (the bot form).
	AvatarPrompt(botID string) (string, error)
	GenerateAvatar(botID, prompt string) (preview string, err error)
	AvatarPreview(botID, preview string) ([]byte, error)
	UseAvatar(botID, preview string) (*bots.Bot, error)
	// Level 5: the same before the bot exists (the form of a new bot).
	// There is no "use": the PNG is kept and sent with PutAvatar.
	DraftAvatarPrompt(name, role, persona string) (string, error)
	GenerateDraftAvatar(prompt string) (preview string, err error)
	DraftAvatarPreview(preview string) ([]byte, error)
	// Level 4 of the API: a temporary chat, and a file uploaded for one
	// (chatID "" is an ordinary upload).
	CreateTemporaryChat(botID string) (*client.ChatInfo, error)
	// … and the open ones of all bots, to go back to or to end: the
	// way out when the server has too many.
	TemporaryChats() (*client.TemporaryList, error)
	EndTemporaryChats() (int, error)
	UploadFileFor(chatID, path string) (*client.Upload, error)
	// Level 6 of the API: what the bot's browser asks before it sends
	// something, and the saved logins (/vault). No call returns a
	// password.
	Confirmations(botID, chatID string) ([]client.Confirmation, error)
	AnswerConfirmation(botID, chatID, id string, yes bool) error
	Vault() ([]client.VaultEntry, error)
	CreateVaultEntry(change client.VaultChange) (*client.VaultEntry, error)
	UpdateVaultEntry(id string, change client.VaultChange) (*client.VaultEntry, error)
	DeleteVaultEntry(id string) error
	// The room with all bots (/group). A send with an id the server has
	// already is taken as done.
	GroupChat() (*client.GroupChat, error)
	SendGroupChat(id, text string) error
	ChangeGroupChat(fields map[string]any) (*client.GroupSettings, error)
	// OpenEvents connects to the stream of what to load again (changes.go).
	OpenEvents(ctx context.Context) (Events, error)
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
