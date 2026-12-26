package shares

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// A share ID grants access. Only its digest can appear in manifests,
// conflict names and diagnostics.
func fingerprint(id string) string {
	sum := sha256.Sum256([]byte(id))
	return hex.EncodeToString(sum[:])
}

type snapshot struct {
	Share  Share
	Photos [][]byte
}

func (s *Store) ReplicaKeys() ([]string, error) {
	files, err := os.ReadDir(s.dir)
	if err != nil {
		return nil, err
	}
	var keys []string
	for _, f := range files {
		if id, ok := isShareFile(f.Name()); ok {
			keys = append(keys, "share/"+fingerprint(id))
		}
		if key, ok := strings.CutSuffix(f.Name(), ".revoked"); ok {
			keys = append(keys, "share/"+key)
		}
	}
	return keys, nil
}

func (s *Store) snapshot(key string) (string, []byte, error) {
	if _, err := os.Stat(filepath.Join(s.dir, key+".revoked")); err == nil {
		return "", []byte("revoked"), nil
	} else if !os.IsNotExist(err) {
		return "", nil, err
	}
	files, err := os.ReadDir(s.dir)
	if err != nil {
		return "", nil, err
	}
	for _, f := range files {
		id, ok := isShareFile(f.Name())
		if !ok || fingerprint(id) != key {
			continue
		}
		var v snapshot
		raw, err := os.ReadFile(s.file(id))
		if err != nil {
			return "", nil, err
		}
		if json.Unmarshal(raw, &v.Share) != nil || v.Share.ID != id {
			return "", nil, ErrNotFound
		}
		if s.expired(&v.Share) {
			return id, []byte("revoked"), nil
		}
		for i := 0; i < v.Share.Photos; i++ {
			photo, err := os.ReadFile(photoName(s.photoDir(id), i))
			if err != nil {
				return "", nil, err
			}
			v.Photos = append(v.Photos, photo)
		}
		data, err := json.Marshal(v)
		return id, data, err
	}
	return "", nil, nil
}

// EnableReplication retains only a digest after a public link is revoked.
func (s *Store) EnableReplication() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.replicate = true
}

func (s *Store) revoke(key, id string) error {
	if !s.replicate {
		if id != "" {
			s.removeLocked(id)
		}
		return nil
	}
	if err := os.WriteFile(filepath.Join(s.dir, key+".revoked"), nil, 0600); err != nil {
		return err
	}
	if id != "" {
		s.removeLocked(id)
	}
	return nil
}

func (s *Store) Replicate(key string, old, next []byte) ([]byte, error) {
	if _, err := hex.DecodeString(key); err != nil || len(key) != 64 {
		return nil, ErrNotFound
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	id, prior, err := s.snapshot(key)
	if err != nil || next == nil {
		return prior, err
	}
	if !bytes.Equal(prior, old) {
		return nil, errors.New("share changed")
	}
	if string(next) == "revoked" {
		return next, s.revoke(key, id)
	}
	var v snapshot
	if prior != nil || json.Unmarshal(next, &v) != nil || !ValidID(v.Share.ID) || fingerprint(v.Share.ID) != key || len(v.Photos) != v.Share.Photos || s.expired(&v.Share) {
		return nil, ErrNotFound
	}
	return next, s.installLocked(&v.Share, v.Photos)
}
