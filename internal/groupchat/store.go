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

func (r *Room) save(s State) error { return r.write(r.path, s) }

// write is writeFile for this room's files, and tells of the change.
func (r *Room) write(path string, v any) error {
	err := writeFile(path, v)
	if err == nil && r.OnChange != nil {
		r.OnChange()
	}
	return err
}

// writeFile replaces a file of the room as a whole, so that a crash
// leaves the old or the new one.
func writeFile(path string, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	// The config volume is mounted read-only in the runner. Its users
	// cannot read the file, which is created at mode 0600.
	f, err := os.CreateTemp(filepath.Dir(path), ".group-chat-")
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
	return os.Rename(f.Name(), path)
}
