// Package bots stores the bot profiles.
//
// A profile (name, persona, model, toggles) and its avatar live on the
// config volume, which the server writes and the agent container mounts
// read-only: a bot can read who it is, but not rewrite it. A bot's own
// directory (memory, chats, workspace) is in the agent's home and is
// created and removed through the runner.
package bots

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

// DefaultModel is what a new bot talks to unless told otherwise.
const DefaultModel = "ollama-cloud/gemma4:31b-cloud"

// MaxRole is the longest role, in characters: it shares a line with
// the name wherever a bot is listed.
const MaxRole = 40

// Label is how a bot is named in one line: the name, and the role
// after it when there is one ("Dr. Lagos · Nutritionist").
func Label(name, role string) string {
	if role == "" {
		return name
	}
	return name + " · " + role
}

// ErrNotFound is returned for an unknown bot id.
var ErrNotFound = errors.New("bots: not found")

// Bot is one profile. The id never changes: pi's session files record
// the bot's directory, which is named after it.
type Bot struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Role is what the bot is to the person ("Nutritionist"), shown
	// beside the name and told to the bot; "" for a bot without one.
	Role          string    `json:"role"`
	Persona       string    `json:"persona"`
	Model         string    `json:"model"` // "provider/id"
	Thinking      string    `json:"thinking"`
	Web           bool      `json:"web"`            // web_search and web_fetch
	Images        bool      `json:"images"`         // generate_image, where the server has an image model
	Skills        []string  `json:"skills"`         // enabled skill names
	DisabledTools []string  `json:"disabled_tools"` // of read, bash, edit, write, grep, find, ls
	Accent        string    `json:"accent"`         // "#rrggbb"
	Created       time.Time `json:"created"`
	// AvatarVersion changes with the avatar and is its ETag; 0 means the
	// default avatar.
	AvatarVersion int64 `json:"avatar_version"`
	// The browser tool, its submit policy and the vault entries the bot
	// may use (browsing.go); their fields are in the profile's top level.
	Browsing
}

// Home is what the store needs done in the agent's home.
type Home interface {
	Mkdir(path string) error
	Write(path string, data []byte) error
	Rename(from, to string) error
}

// Store keeps the profiles under <config>/bots/<id>/bot.json.
type Store struct {
	dir  string
	home Home
	mu   sync.Mutex
}

// NewStore uses configDir/bots, creating it.
func NewStore(configDir string, home Home) (*Store, error) {
	dir := filepath.Join(configDir, "bots")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	return &Store{dir: dir, home: home}, nil
}

var (
	idRE     = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)
	modelRE  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:~-]{0,63}/[A-Za-z0-9][A-Za-z0-9._:/~-]{0,127}$`)
	nameRE   = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)
	accentRE = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)
)

var thinkingLevels = []string{"off", "minimal", "low", "medium", "high"}

// NewID returns a random uuid (version 4).
func NewID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// normalize fills defaults and rejects values that would not survive as
// pi arguments or file names.
func (b *Bot) normalize() error {
	b.Name = strings.TrimSpace(b.Name)
	if b.Name == "" || utf8.RuneCountInString(b.Name) > 60 {
		return errors.New("a bot needs a name of at most 60 characters")
	}
	b.Role = strings.TrimSpace(b.Role)
	if utf8.RuneCountInString(b.Role) > MaxRole || strings.IndexFunc(b.Role, unicode.IsControl) >= 0 {
		return fmt.Errorf("a role is one line of at most %d characters", MaxRole)
	}
	if len(b.Persona) > 8000 {
		return errors.New("the persona is longer than 8000 characters")
	}
	if b.Model == "" {
		b.Model = DefaultModel
	}
	if b.Thinking == "" {
		b.Thinking = "off"
	}
	if b.Accent == "" {
		b.Accent = "#5b8def"
	}
	switch {
	case !modelRE.MatchString(b.Model):
		return fmt.Errorf("bad model %q (want provider/id)", b.Model)
	case !slices.Contains(thinkingLevels, b.Thinking):
		return fmt.Errorf("bad thinking level %q", b.Thinking)
	case !accentRE.MatchString(b.Accent):
		return fmt.Errorf("bad accent colour %q", b.Accent)
	}
	if err := b.Browsing.normalize(); err != nil {
		return err
	}
	b.Skills, b.DisabledTools = clean(b.Skills), clean(b.DisabledTools)
	for _, n := range append(slices.Clone(b.Skills), b.DisabledTools...) {
		if !nameRE.MatchString(n) {
			return fmt.Errorf("bad name %q", n)
		}
	}
	return nil
}

// clean sorts, deduplicates and never returns nil, so the JSON has [].
func clean(in []string) []string {
	out := slices.Clone(in)
	sort.Strings(out)
	out = slices.Compact(out)
	if out == nil {
		out = []string{}
	}
	return out
}

func (s *Store) file(id string) string { return filepath.Join(s.dir, id, "bot.json") }

// List returns all bots, oldest first.
func (s *Store) List() ([]Bot, error) {
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return nil, err
	}
	list := []Bot{}
	for _, e := range entries {
		if b, err := s.Get(e.Name()); err == nil {
			list = append(list, *b)
		}
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Created.Before(list[j].Created) })
	return list, nil
}

// Get returns one bot.
func (s *Store) Get(id string) (*Bot, error) {
	if !idRE.MatchString(id) {
		return nil, ErrNotFound
	}
	data, err := os.ReadFile(s.file(id))
	if err != nil {
		return nil, ErrNotFound
	}
	var b Bot
	if err := json.Unmarshal(data, &b); err != nil {
		return nil, err
	}
	b.ID = id
	return &b, nil
}

// ProfileExists distinguishes a deleted profile from a store that cannot
// be checked, without needing to decode profiles that could be malformed.
func (s *Store) ProfileExists(id string) (bool, error) {
	if !idRE.MatchString(id) {
		return false, ErrNotFound
	}
	root, err := os.OpenRoot(s.dir)
	if err != nil {
		return false, err
	}
	defer root.Close()
	_, err = root.Stat(filepath.Join(id, "bot.json"))
	if os.IsNotExist(err) {
		return false, nil
	}
	return err == nil, err
}

// save writes the profile world-readable through a temporary file: the
// extension in the other container reads it before every run and must
// never see half of it.
func (s *Store) save(b *Bot) error {
	return s.saveProfile(b, false)
}
func (s *Store) saveProfile(b *Bot, pending bool) error {
	data, err := json.MarshalIndent(struct {
		*Bot
		Pending bool `json:"pending_access,omitempty"`
	}{b, pending}, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.file(b.ID)), 0o755); err != nil {
		return err
	}
	tmp := s.file(b.ID) + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, s.file(b.ID))
}

// Create stores a new bot and makes its directory in the agent's home.
func (s *Store) Create(b Bot) (*Bot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	b.ID, b.Created, b.AvatarVersion = NewID(), time.Now().UTC(), 0
	if err := b.normalize(); err != nil {
		return nil, err
	}
	base := "bots/" + b.ID
	for _, d := range []string{base + "/sessions", base + "/memory"} {
		if err := s.home.Mkdir(d); err != nil {
			return nil, err
		}
	}
	index := "# Memory index\n\nOne line per file in memory/, with what it holds.\n"
	if err := s.home.Write(base+"/MEMORY.md", []byte(index)); err != nil {
		return nil, err
	}
	if err := s.save(&b); err != nil {
		return nil, err
	}
	return &b, nil
}

// Update applies change to a bot and stores it. The id, the creation
// time and the avatar version are not the caller's to change.
func (s *Store) Update(id string, change func(*Bot)) (*Bot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, err := s.Get(id)
	if err != nil {
		return nil, err
	}
	created, avatar := b.Created, b.AvatarVersion
	change(b)
	b.ID, b.Created, b.AvatarVersion = id, created, avatar
	if err := b.normalize(); err != nil {
		return nil, err
	}
	return b, s.save(b)
}

// Duplicate copies a bot's profile and avatar under a new id. It is the
// template mechanism: chats and memory are not copied.
func (s *Store) Duplicate(id string) (*Bot, error) {
	src, err := s.Get(id)
	if err != nil {
		return nil, err
	}
	copyOf := *src
	// A copy is a template. The saved logins do not come along: which
	// bot may use one is decided per bot, by the owner.
	copyOf.Vault = nil
	copyOf.Name = clipName(src.Name + " copy")
	b, err := s.Create(copyOf)
	if err != nil {
		return nil, err
	}
	if png, err := os.ReadFile(s.avatarFile(id)); err == nil {
		return s.storeAvatar(b.ID, png)
	}
	return b, nil
}

func clipName(n string) string {
	if r := []rune(n); len(r) > 60 {
		return string(r[:60])
	}
	return n
}

// Delete moves the bot's profile and its home directory to the trash on
// their volumes. Nothing is erased: a mistaken delete is a rename back.
func (s *Store) Delete(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.Get(id); err != nil {
		return err
	}
	stamp := time.Now().UTC().Format("20060102-150405")
	if err := s.home.Rename("bots/"+id, "trash/"+stamp+"-"+id); err != nil {
		return err
	}
	trash := filepath.Join(filepath.Dir(s.dir), "trash")
	if err := os.MkdirAll(trash, 0o755); err != nil {
		return err
	}
	return os.Rename(filepath.Join(s.dir, id), filepath.Join(trash, stamp+"-"+id))
}

// Seed creates the starter bot of a fresh install.
func (s *Store) Seed(model string) error {
	list, err := s.List()
	if err != nil || len(list) > 0 {
		return err
	}
	_, err = s.Create(Bot{
		Name:     "Assistant",
		Browsing: Browsing{Browser: true},
		Persona:  "You are a friendly, curious assistant. You answer briefly first and go deeper when asked.",
		Model:    model,
		Web:      true,
		Skills:   []string{"bots", "nutrition", "research"},
	})
	return err
}
