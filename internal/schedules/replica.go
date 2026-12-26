package schedules

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
)

// Never transfer ownership of a running job. Only the coordinator
// starts the scheduler, including after a passive server restart.
func (s *Store) Replicate(expected, next []byte) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var data []byte
	if _, err := os.Stat(s.path); err == nil {
		data, err = json.Marshal(s.data)
		if err != nil {
			return nil, err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	for _, e := range s.data.Schedules {
		if e.InFlight {
			return nil, errors.New("schedule busy")
		}
	}
	if next == nil {
		return data, nil
	}
	var f file
	if !bytes.Equal(data, expected) || json.Unmarshal(next, &f) != nil || f.Chats == nil {
		return nil, errors.New("invalid schedule update")
	}
	for _, e := range f.Schedules {
		if e == nil || e.InFlight || e.ID == "" || e.Bot == "" {
			return nil, errors.New("invalid schedule")
		}
	}
	old := s.data
	s.data = f
	if err := s.saveLocked(); err != nil {
		s.data = old
		return nil, err
	}
	return next, nil
}
