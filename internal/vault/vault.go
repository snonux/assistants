// Package vault keeps the logins the bots may use on web sites.
//
// The rule it serves: a stored password never reaches the agent
// container, the model, a chat, a session file or a log. So the store
// is the server's alone (a directory of the config volume that only
// the server's account can enter), it is encrypted at rest, and its API
// has two faces: Info, which is everything but the password and is what
// the clients and the bots get, and Secret, which only the browser
// forwarder calls to hand the password to the browser daemon.
package vault

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

// Limits of an entry. A password of several kilobytes is a mistake (a
// pasted file), and every byte of it would be typed into a page.
const (
	MaxLabel    = 60
	MaxUsername = 200
	MaxPassword = 1000
	// MinPassword is the shortest password the vault keeps. A password is
	// blotted out of every text the browser returns, and a string under
	// four characters would have to be blotted out of half the words of a
	// page; so it is not blotted out, and such a password would reach the
	// model whenever a page echoed it. The vault does not keep one.
	MinPassword = 4
	MaxNotes    = 2000
	MaxOrigins  = 5
	MaxEntries  = 200
)

// ErrNotFound is returned for an unknown entry id.
var ErrNotFound = errors.New("vault: not found")

// ErrShortPassword is returned for a new password, or a replacement,
// under MinPassword characters.
var ErrShortPassword = errors.New("a password needs at least 4 characters: a shorter one could not be kept out of what the model sees")

// Info is an entry without its password: what the owner's clients list
// and what a bot may be told.
type Info struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	// Origins are the sites the login belongs to, each as scheme, host
	// and port ("https://example.org"). The password is typed only into
	// a page of exactly one of them.
	Origins  []string `json:"origins"`
	Username string   `json:"username"`
	Notes    string   `json:"notes,omitempty"`
	// TOTP says a one-time-code seed is configured. The seed is write-
	// only: it is never listed, and a code is made on the server when
	// the browser asks for one.
	TOTP    bool      `json:"totp"`
	Created time.Time `json:"created"`
	Updated time.Time `json:"updated"`
}

// entry is what is stored: the Info and the password.
type entry struct {
	Info
	Password   string `json:"password"`
	TOTPSecret string `json:"totp_secret,omitempty"`
}

// Change is what a client sends to create or update an entry. A nil
// field is left as it is; on create, label, origins and password are
// needed.
type Change struct {
	Label    *string   `json:"label"`
	Origins  *[]string `json:"origins"`
	Username *string   `json:"username"`
	Password *string   `json:"password"`
	Notes    *string   `json:"notes"`
	// TOTP: the base32 seed, or "" to clear it. Nil on an update keeps
	// the stored seed; it is never sent back by a client that edits.
	TOTP *string `json:"totp_secret,omitempty"`
}

// Store is the vault. All of it is held in memory, decrypted, for as
// long as the server runs: it is a few kilobytes, and the server is the
// process that must be able to use it without anybody typing a key.
type Store struct {
	file string
	seal *sealer
	now  func() time.Time
	id   func() string

	mu      sync.Mutex
	entries []entry
}

// Open reads the vault in dir, creating the directory (0700: the agent
// container mounts the same volume read-only under another account and
// must not get in). key is ASSISTANTS_VAULT_KEY; when it is empty a key
// is made and kept in keyFile (0600), which protects the vault against
// nothing but a copy of the vault file alone.
func Open(dir, key, keyFile string, newID func() string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	// MkdirAll leaves an existing directory's mode alone.
	if err := os.Chmod(dir, 0o700); err != nil {
		return nil, err
	}
	if key == "" {
		var err error
		if key, err = localKey(keyFile); err != nil {
			return nil, err
		}
	}
	s := &Store{file: filepath.Join(dir, "vault.enc"), now: time.Now, id: newID}
	data, err := os.ReadFile(s.file)
	switch {
	case errors.Is(err, os.ErrNotExist):
		s.seal, err = newSealer(key, nil)
		return s, err
	case err != nil:
		return nil, err
	}
	if s.seal, s.entries, err = unseal(key, data); err != nil {
		return nil, fmt.Errorf("the vault file %s cannot be opened with this key (ASSISTANTS_VAULT_KEY changed?): %w", s.file, err)
	}
	return s, nil
}

// saveLocked writes the vault through a temporary file, so that a
// crash leaves the old vault or the new one.
func (s *Store) saveLocked() error {
	data, err := s.seal.seal(s.entries)
	if err != nil {
		return err
	}
	tmp := s.file + ".tmp"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync() // the new vault is on the disk before it replaces the old one
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, s.file); err != nil {
		return err
	}
	syncDir(filepath.Dir(s.file))
	return nil
}

// syncDir makes the renaming itself reach the disk, so that a power
// loss leaves either the whole old vault or the whole new one. A file
// system that cannot sync a directory is not treated as a failure: the
// vault is written and renamed by then.
func syncDir(dir string) {
	d, err := os.Open(dir)
	if err != nil {
		return
	}
	defer d.Close()
	_ = d.Sync()
}

// List returns every entry without its password, by label.
func (s *Store) List() []Info {
	s.mu.Lock()
	defer s.mu.Unlock()
	list := make([]Info, 0, len(s.entries))
	for _, e := range s.entries {
		list = append(list, e.info())
	}
	sort.SliceStable(list, func(i, j int) bool { return strings.ToLower(list[i].Label) < strings.ToLower(list[j].Label) })
	return list
}

// info is a copy that shares no slice with the stored entry.
func (e entry) info() Info {
	in := e.Info
	in.Origins = slices.Clone(e.Origins)
	return in
}

// Info returns one entry without its password.
func (s *Store) Info(id string) (Info, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if i := s.indexLocked(id); i >= 0 {
		return s.entries[i].info(), nil
	}
	return Info{}, ErrNotFound
}

// Secret returns an entry's password. Its one caller is the browser
// forwarder, which gives it to the daemon's fill_secret and to nothing
// else: no log line, no error text, no result.
func (s *Store) Secret(id string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if i := s.indexLocked(id); i >= 0 {
		return s.entries[i].Password, nil
	}
	return "", ErrNotFound
}

// BasicAuth resolves only a login assigned to the caller. Recheck the
// origin while reading the password in case the entry has been edited.
func (s *Store) BasicAuth(allowed []string, name, origin string) (string, string, error) {
	info, err := s.Pick(allowed, name, origin)
	if err != nil {
		return "", "", err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if i := s.indexLocked(info.ID); i >= 0 && slices.Contains(s.entries[i].Origins, origin) {
		return s.entries[i].Username, s.entries[i].Password, nil
	}
	return "", "", ErrNotFound
}

func (s *Store) indexLocked(id string) int {
	return slices.IndexFunc(s.entries, func(e entry) bool { return e.ID == id })
}

// Create stores a new entry.
func (s *Store) Create(c Change) (Info, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.entries) >= MaxEntries {
		return Info{}, fmt.Errorf("the vault holds %d logins, which is its limit", MaxEntries)
	}
	now := s.now().UTC()
	e := entry{Info: Info{ID: s.id(), Created: now, Updated: now}}
	if err := e.apply(c); err != nil {
		return Info{}, err
	}
	if e.Password == "" {
		return Info{}, errors.New("a login needs a password")
	}
	if utf8.RuneCountInString(e.Password) < MinPassword {
		return Info{}, ErrShortPassword
	}
	e.TOTP = e.TOTPSecret != ""
	s.entries = append(s.entries, e)
	if err := s.saveLocked(); err != nil {
		s.entries = s.entries[:len(s.entries)-1]
		return Info{}, err
	}
	return e.info(), nil
}

// Update changes an entry. A password that is not sent stays: the
// clients never hold one to send back.
func (s *Store) Update(id string, c Change) (Info, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.indexLocked(id)
	if i < 0 {
		return Info{}, ErrNotFound
	}
	old := s.entries[i]
	e := old
	e.Origins = slices.Clone(old.Origins)
	if err := e.apply(c); err != nil {
		return Info{}, err
	}
	if c.Password != nil && *c.Password != "" && utf8.RuneCountInString(e.Password) < MinPassword {
		return Info{}, ErrShortPassword
	}
	e.TOTP = e.TOTPSecret != ""
	e.Updated = s.now().UTC()
	s.entries[i] = e
	if err := s.saveLocked(); err != nil {
		s.entries[i] = old
		return Info{}, err
	}
	return e.info(), nil
}

// Delete removes an entry.
func (s *Store) Delete(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.indexLocked(id)
	if i < 0 {
		return ErrNotFound
	}
	old := slices.Clone(s.entries)
	s.entries = slices.Delete(s.entries, i, i+1)
	if err := s.saveLocked(); err != nil {
		s.entries = old
		return err
	}
	return nil
}

// apply takes a change into an entry and checks the result.
func (e *entry) apply(c Change) error {
	if c.Label != nil {
		e.Label = strings.Join(strings.Fields(*c.Label), " ")
	}
	if c.Username != nil {
		e.Username = strings.TrimSpace(*c.Username)
	}
	if c.Notes != nil {
		e.Notes = strings.TrimSpace(*c.Notes)
	}
	if c.Password != nil && *c.Password != "" {
		e.Password = *c.Password
	}
	if c.TOTP != nil {
		seed, err := normalizeTOTP(*c.TOTP)
		if err != nil {
			return err
		}
		e.TOTPSecret = seed
	}
	if c.Origins != nil {
		origins, err := Origins(*c.Origins)
		if err != nil {
			return err
		}
		e.Origins = origins
	}
	return e.check()
}

func (e *entry) check() error {
	switch {
	case e.Label == "" || utf8.RuneCountInString(e.Label) > MaxLabel:
		return fmt.Errorf("a login needs a label of at most %d characters", MaxLabel)
	case len(e.Origins) == 0:
		return errors.New("a login needs the site it is for, like https://example.org")
	case utf8.RuneCountInString(e.Username) > MaxUsername || hasControl(e.Username):
		return fmt.Errorf("the user name is one line of at most %d characters", MaxUsername)
	case utf8.RuneCountInString(e.Password) > MaxPassword || hasControl(e.Password):
		return fmt.Errorf("the password is one line of at most %d characters", MaxPassword)
	case utf8.RuneCountInString(e.Notes) > MaxNotes:
		return fmt.Errorf("the notes are longer than %d characters", MaxNotes)
	}
	return nil
}

func hasControl(s string) bool { return strings.IndexFunc(s, unicode.IsControl) >= 0 }

// Pick finds the entry a bot means, among the ids it may use. The model
// names a login by its label, its id or its site, in any case; with no
// name, the one login for the page it is on is meant. The error is a
// sentence for the model and names what it can choose from.
func (s *Store) Pick(allowed []string, name, pageOrigin string) (Info, error) {
	var mine []Info
	for _, in := range s.List() {
		if slices.Contains(allowed, in.ID) {
			mine = append(mine, in)
		}
	}
	if len(mine) == 0 {
		return Info{}, errors.New("this bot has no saved logins. Tell the user: they can add one in the vault and allow it for this bot")
	}
	name = strings.TrimSpace(name)
	var hits []Info
	for _, in := range mine {
		if name == "" && slices.Contains(in.Origins, pageOrigin) || name != "" && in.named(name) {
			hits = append(hits, in)
		}
	}
	switch {
	case len(hits) == 1:
		return hits[0], nil
	case len(hits) > 1:
		return Info{}, fmt.Errorf("several saved logins match: %s. Say which one with its label", Labels(hits))
	case name == "":
		return Info{}, fmt.Errorf("no saved login is for this page (%s). The saved logins are: %s", pageOrigin, Labels(mine))
	}
	return Info{}, fmt.Errorf("there is no saved login %q. The saved logins are: %s", name, Labels(mine))
}

// named reports whether a model's word for a login means this one: the
// label, the id, an origin, or an origin's host.
func (in Info) named(name string) bool {
	if strings.EqualFold(name, in.Label) || name == in.ID {
		return true
	}
	if o, err := Origin(name); err == nil && slices.Contains(in.Origins, o) {
		return true
	}
	for _, o := range in.Origins {
		if _, host, _ := strings.Cut(o, "://"); strings.EqualFold(host, name) {
			return true
		}
	}
	return false
}

// Labels lists logins for a sentence: "Gazette" (https://example.org), ….
func Labels(list []Info) string {
	parts := make([]string, 0, len(list))
	for _, in := range list {
		parts = append(parts, fmt.Sprintf("%q (%s)", in.Label, strings.Join(in.Origins, ", ")))
	}
	return strings.Join(parts, "; ")
}
