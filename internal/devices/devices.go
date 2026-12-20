// Package devices keeps only hashes of pairing codes and device credentials
// in the daemon's private state, shared with the local operator command.
package devices

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type Store string

func Open(config string) Store                 { return Store(filepath.Join(config, "state", "devices")) }
func Digest(s string) string                   { return fmt.Sprintf("%x", sha256.Sum256([]byte(s))) }
func (s Store) file(kind, value string) string { return filepath.Join(string(s), kind+Digest(value)) }
func (s Store) issue(kind string) (string, error) {
	if err := os.MkdirAll(string(s), 0700); err != nil {
		return "", err
	}
	secret := rand.Text()
	if kind == "code-" {
		secret = secret[:16]
	}
	f, err := os.OpenFile(s.file(kind, secret), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return "", err
	}
	return secret, f.Close()
}
func (s Store) Pair(code string) (string, error) {
	p := s.file("code-", code)
	st, err := os.Stat(p)
	if err != nil || os.Remove(p) != nil || time.Since(st.ModTime()) > 5*time.Minute {
		return "", errors.New("invalid pairing code")
	}
	return s.issue("device-")
}
func (s Store) Valid(token string) bool {
	_, err := os.Stat(s.file("device-", token))
	return token != "" && err == nil
}
func (s Store) Revoke(id string) error {
	if _, err := hex.DecodeString(id); err != nil || len(id) != 64 {
		return errors.New("invalid device id")
	}
	return os.Remove(filepath.Join(string(s), "device-"+id))
}
func (s Store) Command(args []string) error {
	switch {
	case len(args) == 1 && args[0] == "pair-device":
		code, err := s.Code()
		if err == nil {
			fmt.Println(code)
		}
		return err
	case len(args) == 1 && args[0] == "list-devices":
		files, err := os.ReadDir(string(s))
		if os.IsNotExist(err) {
			return nil
		}
		for _, f := range files {
			if id, ok := strings.CutPrefix(f.Name(), "device-"); ok {
				fmt.Println(id)
			}
		}
		return err
	case len(args) == 2 && args[0] == "revoke-device":
		return s.Revoke(args[1])
	}
	return errors.New("usage: assistantsd [pair-device | list-devices | revoke-device ID]")
}

func (s Store) Code() (string, error) { return s.issue("code-") }
