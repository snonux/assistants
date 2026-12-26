package bots

import (
	"bytes"
	"encoding/json"
	"errors"
	"time"
)

// Profile is the portable subset. Grants, saved-login access, browser policy,
// enabled skills and local avatar versions travel separately on full replicas.
type Profile struct {
	ID, Name, Role, Persona, Model, Thinking, Accent string
	Created                                          time.Time
}

func profile(b *Bot) Profile {
	return Profile{b.ID, b.Name, b.Role, b.Persona, b.Model, b.Thinking, b.Accent, b.Created}
}

func (s *Store) Portable(id string) ([]byte, error) {
	exists, err := s.ProfileExists(id)
	if err != nil || !exists {
		return nil, err
	}
	b, err := s.Get(id)
	if err != nil {
		return nil, err
	}
	return json.Marshal(profile(b))
}

func (s *Store) ReplaceProfile(id string, expected, next []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	var p Profile
	if !idRE.MatchString(id) || json.Unmarshal(next, &p) != nil || p.ID != id || p.Created.IsZero() {
		return errors.New("invalid profile")
	}
	data, err := s.Portable(id)
	if err != nil {
		return err
	}
	if !bytes.Equal(data, expected) {
		return errors.New("profile changed")
	}
	b := &Bot{ID: id, Created: p.Created, DisabledTools: []string{"read", "bash", "edit", "write", "grep", "find", "ls"}}
	pending := true
	if data != nil {
		if b, err = s.Get(id); err != nil {
			return err
		}
		// A pass can end between a bot's profile and its permissions. The
		// next profile must not make the placeholder count as a decision.
		if pending, err = s.pendingAccess(id); err != nil {
			return err
		}
	}
	b.Name, b.Role, b.Persona, b.Model, b.Thinking, b.Accent = p.Name, p.Role, p.Persona, p.Model, p.Thinking, p.Accent
	if err = b.normalize(); err != nil {
		return err
	}
	encoded, err := json.Marshal(profile(b))
	if err != nil || !bytes.Equal(encoded, next) {
		return errors.New("noncanonical profile")
	}
	if data == nil {
		for _, dir := range []string{"sessions", "memory"} {
			if err = s.home.Mkdir("bots/" + id + "/" + dir); err != nil {
				return err
			}
		}
	}
	return s.saveProfile(b, pending)
}
