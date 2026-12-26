package bots

import (
	"bytes"
	"encoding/json"
	"errors"
	"image/png"
	"os"
)

type access struct {
	Web, Images           bool
	Skills, DisabledTools []string
	Browsing
}
type avatar struct {
	Version int64
	PNG     []byte
}

func permissions(b *Bot) []byte {
	data, _ := json.Marshal(access{b.Web, b.Images, b.Skills, b.DisabledTools, b.Browsing})
	return data
}

// A freshly imported profile starts locked down. Its placeholder must
// never compete with the real permissions, even after a restart.
func (s *Store) extra(b *Bot, picture bool) ([]byte, error) {
	if picture {
		if b.AvatarVersion == 0 {
			return nil, nil
		}
		data, err := os.ReadFile(s.avatarFile(b.ID))
		if err != nil {
			return nil, err
		}
		return json.Marshal(avatar{b.AvatarVersion, data})
	}
	if pending, err := s.pendingAccess(b.ID); err != nil || pending {
		return nil, err
	}
	return permissions(b), nil
}

// pendingAccess reports whether the bot still has the placeholder.
func (s *Store) pendingAccess(id string) (bool, error) {
	data, err := os.ReadFile(s.file(id))
	if err != nil {
		return false, err
	}
	var meta struct {
		Pending bool `json:"pending_access"`
	}
	err = json.Unmarshal(data, &meta)
	return meta.Pending, err
}

func (s *Store) ReplicateExtra(id string, picture bool, expected, next []byte) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	exists, err := s.ProfileExists(id)
	if err != nil {
		return nil, err
	}
	if !exists && next == nil {
		return nil, nil
	}
	b, err := s.Get(id)
	if err != nil {
		return nil, err
	}
	data, err := s.extra(b, picture)
	if err != nil || next == nil {
		return data, err
	}
	if !bytes.Equal(expected, data) {
		return nil, errors.New("bot changed")
	}
	if picture {
		return next, s.installPicture(b, next)
	}
	var a access
	if json.Unmarshal(next, &a) != nil {
		return nil, errors.New("invalid access")
	}
	b.Web, b.Images, b.Skills, b.DisabledTools, b.Browsing = a.Web, a.Images, a.Skills, a.DisabledTools, a.Browsing
	if b.normalize() != nil || !bytes.Equal(permissions(b), next) {
		return nil, errors.New("invalid permissions")
	}
	return next, s.save(b)
}

func (s *Store) installPicture(b *Bot, next []byte) error {
	var a avatar
	if json.Unmarshal(next, &a) != nil || a.Version <= 0 || len(a.PNG) > AvatarMaxBytes {
		return errors.New("invalid picture")
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(a.PNG))
	if err != nil || cfg.Width != avatarSize || cfg.Height != avatarSize {
		return errors.New("invalid avatar dimensions")
	}
	if _, err = png.Decode(bytes.NewReader(a.PNG)); err != nil {
		return err
	}
	return s.writeAvatar(b, a.PNG, a.Version)
}
