package groupchat

import (
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"
)

// The lengths of a reply the owner can ask for.
const (
	LengthBrief    = "brief"
	LengthNormal   = "normal"
	LengthDetailed = "detailed"
)

// MaxReplies is the most bots one message can be put to: every one is a
// model run the owner pays for.
const MaxReplies = 8

// SwitchedOff is what clients show, and a send is refused with, while
// the owner has the room off.
const SwitchedOff = "The group chat is switched off."

var ErrSettings = errors.New("Probabilities are 0 to 100, bots per message 1 to 8, and the reply length brief, normal or detailed.")

// Settings is how the bots behave in the room. They are the server's,
// not a client's: the bots answer here whichever client asked.
type Settings struct {
	Enabled bool `json:"enabled"`
	// ReplyChance is the percentage of messages naming no bot that get
	// an answer; at 0 only a bot that is named speaks.
	ReplyChance int `json:"reply_chance"`
	// FollowupChance is the percentage at which one more bot is asked
	// after a reply that hands over to nobody.
	FollowupChance int `json:"followup_chance"`
	// MaxReplies is how many bots one message is put to at most.
	MaxReplies int `json:"max_replies"`
	// Handoffs lets a bot's @handle give another bot the next turn.
	Handoffs    bool   `json:"handoffs"`
	ReplyLength string `json:"reply_length"`
	// Muted are the ids of the bots that sit out.
	Muted []string `json:"muted"`
}

// DefaultSettings is how the room behaved before it had settings.
func DefaultSettings() Settings {
	return Settings{Enabled: true, ReplyChance: 100, FollowupChance: 50, MaxReplies: 4,
		Handoffs: true, ReplyLength: LengthBrief, Muted: []string{}}
}

// Change is a partial update: a nil field stays as it is, so that two
// clients changing different settings do not undo each other.
type Change struct {
	Enabled        *bool     `json:"enabled"`
	ReplyChance    *int      `json:"reply_chance"`
	FollowupChance *int      `json:"followup_chance"`
	MaxReplies     *int      `json:"max_replies"`
	Handoffs       *bool     `json:"handoffs"`
	ReplyLength    *string   `json:"reply_length"`
	Muted          *[]string `json:"muted"`
}

func assign[T any](to *T, from *T) {
	if from != nil {
		*to = *from
	}
}

func (c Change) apply(s Settings) Settings {
	assign(&s.Enabled, c.Enabled)
	assign(&s.ReplyChance, c.ReplyChance)
	assign(&s.FollowupChance, c.FollowupChance)
	assign(&s.MaxReplies, c.MaxReplies)
	assign(&s.Handoffs, c.Handoffs)
	assign(&s.ReplyLength, c.ReplyLength)
	assign(&s.Muted, c.Muted)
	if s.Muted == nil {
		s.Muted = []string{} // a list in the JSON, never null
	}
	return s
}

func (s Settings) valid() bool {
	percent := func(n int) bool { return n >= 0 && n <= 100 }
	return percent(s.ReplyChance) && percent(s.FollowupChance) &&
		s.MaxReplies >= 1 && s.MaxReplies <= MaxReplies &&
		slices.Contains([]string{LengthBrief, LengthNormal, LengthDetailed}, s.ReplyLength)
}

// Settings reads the settings; without a file they are the defaults,
// and a field the file does not know yet has its default.
func (r *Room) Settings() (Settings, error) {
	r.setMu.Lock()
	defer r.setMu.Unlock()
	return r.loadSettings()
}

func (r *Room) loadSettings() (Settings, error) {
	s := DefaultSettings()
	data, err := os.ReadFile(r.settingsPath())
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	err = json.Unmarshal(data, &s)
	return s, err
}

// Change updates the settings. They count from the next bot on, also in
// a turn that is under way; switching the room off ends that turn.
func (r *Room) Change(c Change) (Settings, error) {
	r.setMu.Lock()
	defer r.setMu.Unlock()
	s, err := r.loadSettings()
	if err != nil {
		return s, err
	}
	next := c.apply(s)
	if !next.valid() {
		return s, ErrSettings
	}
	if err := r.write(r.settingsPath(), next); err != nil {
		return s, err
	}
	if !next.Enabled {
		r.stop()
	}
	return next, nil
}

// stop ends the turn that is running, if there is one.
func (r *Room) stop() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.cancel != nil {
		r.cancel()
	}
}

// settingsPath is beside the transcript. A file of its own: a running
// turn rewrites the whole transcript and would undo a change.
func (r *Room) settingsPath() string {
	return strings.TrimSuffix(r.path, ".json") + "-settings.json"
}

// unmuted is the bots that take part.
func (s Settings) unmuted(bots []Participant) []Participant {
	return slices.DeleteFunc(slices.Clone(bots), func(p Participant) bool { return slices.Contains(s.Muted, p.ID) })
}
