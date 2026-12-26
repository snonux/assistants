package groupchat

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
)

// Replicate transfers the persisted room without replaying a turn.
func (r *Room) Replicate(settings bool, expected, next []byte) ([]byte, error) {
	path := r.path
	if settings {
		r.setMu.Lock()
		defer r.setMu.Unlock()
		path = r.settingsPath()
	} else {
		r.mu.Lock()
		defer r.mu.Unlock()
		if r.running {
			return nil, errors.New("room busy")
		}
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		err = nil
	}
	if err == nil && data != nil && !settings {
		data, err = r.portableLocked(data)
	}
	if err != nil || next == nil {
		return data, err
	}
	if !bytes.Equal(expected, data) {
		return nil, errors.New("room changed")
	}
	if settings {
		var v Settings
		if json.Unmarshal(next, &v) != nil || !v.valid() {
			return nil, ErrSettings
		}
		if err = r.write(path, v); err == nil && !v.Enabled {
			r.stop()
		}
		return next, err
	}
	var v State
	if json.Unmarshal(next, &v) != nil || v.Running {
		return nil, errors.New("invalid room")
	}
	return next, r.save(v)
}

// portableLocked is the transcript without the mark of a turn that a
// server stop cut off. The other server refuses a running room, and
// nothing would clear the mark before somebody writes in the room again.
func (r *Room) portableLocked(data []byte) ([]byte, error) {
	var s State
	if err := json.Unmarshal(data, &s); err != nil {
		return nil, err
	}
	if !s.Running {
		return data, nil // byte for byte: the hash of a quiet room must not move
	}
	return json.Marshal(r.settledLocked(s))
}
