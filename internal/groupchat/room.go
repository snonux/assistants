// Package groupchat keeps one owner-only room for the server's bots.
package groupchat

import (
	"context"
	"errors"
	"math/rand/v2"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	// MaxMessageBytes limits both owner messages and published replies.
	MaxMessageBytes = 4000
	maxHistory      = 120
	maxAttempts     = 4
	roundTimeout    = 2 * time.Minute
)

var (
	ErrBusy    = errors.New("The group is still answering.")
	ErrInvalid = errors.New("Enter a new message of at most 4,000 bytes.")
	ErrNoBots  = errors.New("Create a bot before starting a group chat.")
)

type Participant struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Handle  string `json:"handle"`
	Role    string `json:"-"`
	Persona string `json:"-"`
}

type Message struct {
	ID    string    `json:"id"`
	BotID string    `json:"bot_id,omitempty"`
	Name  string    `json:"name"`
	Text  string    `json:"text"`
	At    time.Time `json:"at"`
}

type State struct {
	Messages []Message `json:"messages"`
	Running  bool      `json:"running"`
	Error    string    `json:"error,omitempty"`
}

type Reply func(ctx context.Context, botID, prompt string) (string, error)

type Room struct {
	path  string
	reply Reply
	off   func() string
	pick  func(int) int

	mu      sync.Mutex
	running bool
}

func Open(path string, reply Reply, off func() string) *Room {
	return &Room{path: path, reply: reply, off: off, pick: rand.IntN}
}

func (r *Room) Off() string {
	if r.off == nil {
		return ""
	}
	return r.off()
}

func (r *Room) State() (State, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	s, err := r.load()
	if s.Running && !r.running {
		s.Running = false
		s.Error = "The server stopped during the previous group turn."
	}
	return s, err
}

// Send records the owner's message before starting any reply. The ID
// allows an uncertain client to retry without starting a second turn.
func (r *Room) Send(id, text string, bots []Participant) error {
	text = strings.TrimSpace(text)
	if !messageID.MatchString(id) || text == "" || len(text) > MaxMessageBytes || !utf8.ValidString(text) {
		return ErrInvalid
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	s, err := r.load()
	if err != nil {
		return err
	}
	for _, m := range s.Messages {
		if m.BotID == "" && m.ID == id {
			if m.Text == text {
				return nil
			}
			return ErrInvalid
		}
	}
	if r.running {
		return ErrBusy
	}
	if len(bots) == 0 {
		return ErrNoBots
	}
	s.append(Message{ID: id, Name: "You", Text: text, At: time.Now().UTC()})
	s.Running, s.Error = true, ""
	if err := r.save(s); err != nil {
		return err
	}
	r.running = true
	go r.run(s, slices.Clone(bots))
	return nil
}

func (s *State) append(m Message) {
	s.Messages = append(s.Messages, m)
	if len(s.Messages) > maxHistory {
		s.Messages = s.Messages[len(s.Messages)-maxHistory:]
	}
}

func (r *Room) run(s State, bots []Participant) {
	ctx, cancel := context.WithTimeout(context.Background(), roundTimeout)
	defer cancel()
	defer r.finish(&s)
	last := s.Messages[len(s.Messages)-1].Text
	ownerID := s.Messages[len(s.Messages)-1].ID
	for step := 0; step < maxAttempts && len(bots) > 0 && ctx.Err() == nil; step++ {
		i, named := r.next(last, bots)
		// After a published reply, idle chatter is optional. A direct
		// handoff takes precedence over that stopping chance.
		if !named && step > 0 && last != "" && r.pick(2) == 0 {
			break
		}
		bot := bots[i]
		bots = slices.Delete(bots, i, i+1)
		text, err := r.reply(ctx, bot.ID, prompt(bot, bots, s.Messages))
		last = ""
		if err != nil {
			s.Error = "Some bots could not answer this turn."
			continue
		}
		text = strings.TrimSpace(text)
		if text == "" || strings.EqualFold(text, "PASS") {
			continue
		}
		last = clip(text)
		s.append(Message{ID: ownerID + ":" + bot.ID, BotID: bot.ID, Name: bot.Name, Text: last, At: time.Now().UTC()})
		if err := r.save(s); err != nil {
			s.Error = "The group reply could not be saved."
			break
		}
	}
	if ctx.Err() != nil {
		s.Error = "The group turn reached its time limit."
	}
}

func (r *Room) finish(s *State) {
	r.mu.Lock()
	defer r.mu.Unlock()
	s.Running = false
	_ = r.save(*s) // State reports an interrupted turn if the write failed.
	r.running = false
}

func clip(text string) string {
	if len(text) > MaxMessageBytes {
		text = text[:MaxMessageBytes-len("…")]
		return strings.ToValidUTF8(text, "") + "…"
	}
	return text
}
