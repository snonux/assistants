package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"unicode/utf8"

	"git.buetow.org/assistants/internal/chats"
	"git.buetow.org/assistants/internal/replica"
)

var resourceMu sync.Mutex

func (d ReplicaFiles) Full() bool { return d.Server.FullSync }
func extended(key string) bool {
	kind, _, _ := strings.Cut(key, "/")
	switch kind {
	case "access", "avatar", "state", "skills", "prompts", "share", "receipt":
		return true
	}
	return false
}

func (d ReplicaFiles) extraKeys() ([]string, error) {
	s := d.Server
	keys := []string{"state/settings", "state/read"}
	if s.Shares != nil {
		list, err := s.Shares.ReplicaKeys()
		if err != nil {
			return nil, err
		}
		keys = append(keys, list...)
	}
	if s.UsageProxy != nil {
		keys = append(keys, "state/usage-primary", "state/usage-peer")
	}
	if s.Vault != nil {
		keys = append(keys, "state/vault")
	}
	if s.GroupChat != nil {
		keys = append(keys, "state/group", "state/group-settings")
	}
	if s.Schedules != nil {
		keys = append(keys, "state/schedules")
	}
	if s.Chats.Acks != nil {
		keys = append(keys, "state/acks")
	}
	for _, kind := range []string{"skills", "prompts"} {
		entries, err := os.ReadDir(filepath.Join(s.Config, kind))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		for _, e := range entries {
			name := e.Name()
			if kind == "prompts" {
				if !strings.HasSuffix(name, ".md") {
					continue
				}
				name = strings.TrimSuffix(name, ".md")
			}
			if resourceNameRE.MatchString(name) {
				keys = append(keys, kind+"/"+name)
			}
		}
	}
	return keys, nil
}

func (d ReplicaFiles) extra(key string, old, next []byte) ([]byte, error) {
	s := d.Server
	kind, id, _ := strings.Cut(key, "/")
	switch {
	case kind == "receipt":
		return s.replicateReceipt(id, next)
	case kind == "share" && s.Shares != nil:
		return s.Shares.Replicate(id, old, next)
	case (kind == "access" || kind == "avatar") && uuidPattern.MatchString(id):
		data, err := s.Bots.ReplicateExtra(id, kind == "avatar", old, next)
		if err == nil && next != nil {
			if kind == "access" {
				s.Chats.Invalidate(id)
			}
			s.Changes.Bots()
		}
		return data, err
	case (key == "state/usage-primary" || key == "state/usage-peer") && s.UsageProxy != nil:
		return s.UsageProxy.ReplicateUsage((key == "state/usage-peer") == s.Passive, old, next)
	case key == "state/vault" && s.Vault != nil:
		return s.Vault.Replicate(old, next)
	case key == "state/settings":
		return s.replicateSettings(old, next)
	case key == "state/read":
		return s.replicateMarks(old, next)
	case key == "state/acks" && s.Chats.Acks != nil:
		return s.Chats.Acks.Replicate(old, next)
	case key == "state/schedules" && s.Schedules != nil:
		data, err := s.Schedules.Store.Replicate(old, next)
		if err != nil {
			return nil, replica.ErrChanged
		}
		return data, nil
	case (key == "state/group" || key == "state/group-settings") && s.GroupChat != nil:
		data, err := s.GroupChat.Replicate(key == "state/group-settings", old, next)
		if err != nil {
			return nil, replica.ErrChanged
		}
		return data, nil
	case (kind == "skills" || kind == "prompts") && resourceNameRE.MatchString(id):
		resourceMu.Lock()
		defer resourceMu.Unlock()
		data, err := replaceConfig(s.resourceFile(kind, id), old, next)
		if err == nil && next != nil {
			s.reloadAll()
		}
		return data, err
	}
	return nil, replica.ErrInvalid
}

func replaceConfig(file string, old, next []byte) ([]byte, error) {
	data, err := os.ReadFile(file)
	if errors.Is(err, os.ErrNotExist) {
		err = nil
	}
	if err != nil || next == nil {
		return data, err
	}
	if !bytes.Equal(data, old) {
		return nil, replica.ErrChanged
	}
	if !utf8.Valid(next) || len(bytes.TrimSpace(next)) == 0 {
		return nil, replica.ErrInvalid
	}
	if err = os.MkdirAll(filepath.Dir(file), 0755); err != nil {
		return nil, err
	}
	tmp := file + ".tmp"
	if err = os.WriteFile(tmp, next, 0644); err != nil {
		return nil, err
	}
	return next, os.Rename(tmp, file)
}

func (s *Server) replicateSettings(old, next []byte) ([]byte, error) {
	settingsMu.Lock()
	defer settingsMu.Unlock()
	if next != nil {
		var v Settings
		if json.Unmarshal(next, &v) != nil || !validKeys(v.EditorKeys) || setThemes(&v, &v.Theme, &v.ThemeLight, &v.ThemeDark) != nil {
			return nil, replica.ErrInvalid
		}
	}
	return replaceConfig(s.settingsFile(), old, next)
}

func (s *Server) replicateMarks(old, next []byte) ([]byte, error) {
	s.LoadReadMarks()
	s.read.mu.Lock()
	defer s.read.mu.Unlock()
	data, err := json.Marshal(s.read.marks)
	if err != nil || next == nil {
		return data, err
	}
	if !bytes.Equal(old, data) {
		return nil, replica.ErrChanged
	}
	var marks readMarks
	if json.Unmarshal(next, &marks) != nil || marks.Chats == nil || marks.Baseline.IsZero() {
		return nil, replica.ErrInvalid
	}
	if err = os.WriteFile(s.readFile()+".tmp", next, 0644); err != nil {
		return nil, err
	}
	if err = os.Rename(s.readFile()+".tmp", s.readFile()); err != nil {
		return nil, err
	}
	s.read.marks = marks
	return next, nil
}

// Only the first independent import uses the coordinator's settings.
// Never silently pick a winner for subsequent permission edits.
func (d ReplicaFiles) Merge(key string, base, x, y []byte, first bool) ([]byte, error) {
	if !d.Full() {
		return nil, nil
	}
	if first && (strings.HasPrefix(key, "access/") || key == "state/settings" || key == "state/group-settings") {
		return x, nil
	}
	if key == "state/vault" && d.Server.Vault != nil {
		return d.Server.Vault.Merge(base, x, y)
	}
	if key == "state/acks" {
		return chats.MergeAcks(x, y)
	}
	if key != "state/read" {
		return nil, nil
	}
	var a, b readMarks
	if json.Unmarshal(x, &a) != nil || json.Unmarshal(y, &b) != nil || a.Chats == nil {
		return nil, replica.ErrInvalid
	}
	if b.Baseline.Before(a.Baseline) {
		a.Baseline = b.Baseline
	}
	for id, t := range b.Chats {
		if t.After(a.Chats[id]) {
			a.Chats[id] = t
		}
	}
	if a.Origins == nil {
		a.Origins = map[string]string{}
	}
	for id, from := range b.Origins {
		if prior := a.Origins[id]; prior != "" && prior != from {
			return nil, nil
		}
		a.Origins[id] = from
	}
	return json.Marshal(a)
}
