package vault

import (
	"bytes"
	"errors"
	"maps"
	"os"
	"reflect"
	"slices"
)

// Replicate compares and installs ciphertext under the same lock as
// local edits. Reading the existing envelope keeps idle hashes stable.
func (s *Store) Replicate(expected, next []byte) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	data, err := os.ReadFile(s.file)
	if errors.Is(err, os.ErrNotExist) && len(s.entries) == 0 {
		err = nil
	}
	if err != nil || next == nil {
		return data, err
	}
	if !bytes.Equal(data, expected) {
		return nil, errors.New("vault changed")
	}
	seal, entries, err := unseal(s.key, next)
	if err != nil {
		return nil, errors.New("cannot authenticate vault replica")
	}
	seen := map[string]bool{}
	for i := range entries {
		e := &entries[i]
		if e.ID == "" || seen[e.ID] || e.check() != nil {
			return nil, errors.New("invalid vault replica")
		}
		seen[e.ID] = true
	}
	if err = s.persistLocked(next); err != nil {
		return nil, err
	}
	s.seal, s.entries = seal, entries
	return next, nil
}

// Merge compares entries by stable ID inside the server. Deleting an
// unchanged login wins over keeping it. Two different edits to the same
// login require the owner to choose, including delete versus update.
func (s *Store) Merge(base, left, right []byte) ([]byte, error) {
	versions := [3]map[string]*entry{}
	ids := map[string]bool{}
	for i, raw := range [][]byte{base, left, right} {
		versions[i] = map[string]*entry{}
		if raw == nil {
			continue
		}
		_, list, err := unseal(s.key, raw)
		if err != nil {
			return nil, errors.New("cannot authenticate vault replica")
		}
		for j := range list {
			id := list[j].ID
			if id == "" || versions[i][id] != nil {
				return nil, errors.New("invalid login identity")
			}
			versions[i][id] = &list[j]
			ids[id] = true
		}
	}
	var entries []entry
	for _, id := range slices.Sorted(maps.Keys(ids)) {
		old, a, b := versions[0][id], versions[1][id], versions[2][id]
		switch {
		case reflect.DeepEqual(a, b), reflect.DeepEqual(old, b):
		case reflect.DeepEqual(old, a):
			a = b
		default:
			return nil, nil
		}
		if a != nil {
			entries = append(entries, *a)
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.seal.seal(entries)
}
