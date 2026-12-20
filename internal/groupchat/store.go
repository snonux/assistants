package groupchat

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
)

func (r *Room) load() (State, error) {
	s := State{Messages: []Message{}}
	data, err := os.ReadFile(r.path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return State{}, err
	}
	err = json.Unmarshal(data, &s)
	return s, err
}

func (r *Room) save(s State) error {
	data, err := json.Marshal(s)
	if err != nil {
		return err
	}
	// The config volume is mounted read-only in the runner. Its users
	// cannot read the transcript file, which is created at mode 0600.
	f, err := os.CreateTemp(filepath.Dir(r.path), ".group-chat-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), r.path)
}
