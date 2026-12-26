package api

import (
	"encoding/json"
	"git.buetow.org/assistants/internal/replica"
	"os"
	"path/filepath"
	"strings"
)

func (s *Server) receiptKeys(bot string) ([]string, error) {
	items, err := os.ReadDir(filepath.Join(s.Config, "state", "imports", bot))
	if os.IsNotExist(err) {
		return nil, nil
	}
	var keys []string
	for _, e := range items {
		if uuidPattern.MatchString(e.Name()) {
			keys = append(keys, "receipt/"+bot+"/"+e.Name())
		}
	}
	return keys, err
}

func (s *Server) replicateReceipt(name string, next []byte) ([]byte, error) {
	bot, id, _ := strings.Cut(name, "/")
	if !uuidPattern.MatchString(bot) || !uuidPattern.MatchString(id) {
		return nil, replica.ErrInvalid
	}
	importLock.Lock()
	defer importLock.Unlock()
	file := filepath.Join(s.Config, "state", "imports", bot, id)
	data, err := os.ReadFile(file)
	if os.IsNotExist(err) {
		err = nil
	}
	if err != nil || next == nil {
		return data, err
	}
	var v receipt
	if data != nil || json.Unmarshal(next, &v) != nil || !uuidPattern.MatchString(v.Chat) || v.Revision != id {
		return nil, replica.ErrInvalid
	}
	if _, err = s.Sessions.Find(bot, v.Chat); err != nil {
		return nil, replica.ErrChanged
	}
	if _, err = os.Stat(file + ".pending"); !os.IsNotExist(err) {
		return nil, replica.ErrChanged
	}
	if err = os.MkdirAll(filepath.Dir(file), 0700); err != nil {
		return nil, err
	}
	if err = os.WriteFile(file+".tmp", next, 0600); err != nil {
		return nil, err
	}
	return next, os.Rename(file+".tmp", file)
}
