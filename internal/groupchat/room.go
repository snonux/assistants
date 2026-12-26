// Package groupchat keeps one owner-only room for the server's bots.
package groupchat

import (
	"context"
	"errors"
	"log"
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
	// roundTimeout is the least a turn gets; replyTimeout more for each
	// bot it may be put to, so that a longer round is not cut short.
	roundTimeout = 2 * time.Minute
	replyTimeout = 30 * time.Second
)

var (
	ErrBusy    = errors.New("The group is still answering.")
	ErrInvalid = errors.New("Enter a new message of at most 4,000 bytes.")
	ErrNoBots  = errors.New("Create a bot before starting a group chat.")
	ErrMuted   = errors.New("Every bot is muted in the group chat.")
	ErrOff     = errors.New(SwitchedOff)
)

type Participant struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Handle  string `json:"handle"`
	Muted   bool   `json:"muted,omitempty"`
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
	cancel  context.CancelFunc // ends the running turn; nil without one

	// setMu guards the settings file. Taken before mu, never after it.
	setMu sync.Mutex

	// OnChange, when set, hears that the room or its settings have
	// changed. It is called with locks held and must not call back.
	OnChange func()
}

func Open(path string, reply Reply, off func() string) *Room {
	return &Room{path: path, reply: reply, off: off, pick: rand.IntN}
}

// Off is why nobody can answer right now, "" when the bots can.
func (r *Room) Off() string {
	if s, err := r.Settings(); err == nil && !s.Enabled {
		return SwitchedOff
	}
	if r.off == nil {
		return ""
	}
	return r.off()
}

func (r *Room) State() (State, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	s, err := r.load()
	return r.settledLocked(s), err
}

// settledLocked is a stored state as it really is: the file of a turn that
// a server stop cut off still says that it runs.
func (r *Room) settledLocked(s State) State {
	if s.Running && !r.running {
		s.Running = false
		s.Error = "The server stopped during the previous group turn."
	}
	return s
}

// Send records the owner's message before starting any reply. The ID
// allows an uncertain client to retry without starting a second turn.
func (r *Room) Send(id, text string, bots []Participant) error {
	text = strings.TrimSpace(text)
	if !messageID.MatchString(id) || text == "" || len(text) > MaxMessageBytes || !utf8.ValidString(text) {
		return ErrInvalid
	}
	// Held to the end: a switch to off between this check and the start
	// of the turn would find nothing to stop.
	r.setMu.Lock()
	defer r.setMu.Unlock()
	set, err := r.loadSettings()
	if err != nil {
		return err
	}
	if !set.Enabled {
		return ErrOff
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
	if bots = set.unmuted(bots); len(bots) == 0 {
		return ErrMuted
	}
	s.append(Message{ID: id, Name: "You", Text: text, At: time.Now().UTC()})
	s.Running, s.Error = true, ""
	if err := r.save(s); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), max(roundTimeout, time.Duration(set.MaxReplies)*replyTimeout))
	r.running, r.cancel = true, cancel
	go r.run(ctx, s, bots)
	return nil
}

func (s *State) append(m Message) {
	s.Messages = append(s.Messages, m)
	if len(s.Messages) > maxHistory {
		s.Messages = s.Messages[len(s.Messages)-maxHistory:]
	}
}

// run puts the owner's message to one bot after another. The settings
// are read again for each: a change counts at once.
func (r *Room) run(ctx context.Context, s State, bots []Participant) {
	defer r.finish(&s)
	last := s.Messages[len(s.Messages)-1].Text
	ownerID := s.Messages[len(s.Messages)-1].ID
	for step := 0; len(bots) > 0 && ctx.Err() == nil; step++ {
		set, err := r.Settings()
		if err != nil {
			s.Error = "The group settings could not be read."
			break
		}
		bots = set.unmuted(bots)
		i, ok := r.turn(step, last, bots, set)
		if !ok {
			break
		}
		bot := bots[i]
		bots = slices.Delete(bots, i, i+1)
		text, err := r.reply(ctx, bot.ID, prompt(bot, bots, s.Messages, set))
		last = ""
		if err != nil {
			if ctx.Err() == nil {
				// The room gets a general sentence; why is for the server's owner.
				log.Printf("groupchat: %s gave no reply: %v", bot.ID, err)
				s.Error = "Some bots could not answer this turn."
			}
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
	// A turn the owner stopped by switching the room off is no error.
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		s.Error = "The group turn reached its time limit."
	}
}

func (r *Room) finish(s *State) {
	r.mu.Lock()
	defer r.mu.Unlock()
	s.Running = false
	_ = r.save(*s) // State reports an interrupted turn if the write failed.
	r.cancel()     // releases the timer of a turn that ended in time
	r.running, r.cancel = false, nil
}

func clip(text string) string {
	if len(text) > MaxMessageBytes {
		text = text[:MaxMessageBytes-len("…")]
		return strings.ToValidUTF8(text, "") + "…"
	}
	return text
}
