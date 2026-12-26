package cli

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"git.buetow.org/assistants/internal/bots"
	"git.buetow.org/assistants/internal/direct"
)

// What Direct mode keeps of a server on this machine: who its bots are,
// the turns the server does not have yet, and the end of the last chat.

func serverHash(server string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(server))) }

func profilePath(server string) string {
	return filepath.Join(stateDir(), "direct-"+serverHash(server)+".json")
}

func directStore(server string) *direct.Store {
	return &direct.Store{Dir: filepath.Join(stateDir(), "direct-"+serverHash(server))}
}

// profile is the part of a bot that is needed to choose it, to prompt as
// it and to import for it. NoWeb is the other way round so that a file
// from before this field gives its bots the web, which is their default.
type profile struct {
	ID, Name, Role, Persona string
	NoWeb                   bool
}

func directBots(server string) ([]bots.Bot, error) {
	data, err := os.ReadFile(profilePath(server))
	if errors.Is(err, os.ErrNotExist) {
		return nil, errors.New("no cached bots for this server: run assistants direct refresh when connected or omit -b")
	}
	if err != nil {
		return nil, err
	}
	var profiles []profile
	if err = json.Unmarshal(data, &profiles); err != nil {
		return nil, err
	}
	list := make([]bots.Bot, len(profiles))
	for i, p := range profiles {
		list[i] = bots.Bot{ID: p.ID, Name: p.Name, Role: p.Role, Persona: p.Persona, Web: !p.NoWeb}
	}
	return list, nil
}

// refreshDirect is `assistants direct refresh`. The chat screen does the
// same by itself once Direct mode is set up.
func refreshDirect(w io.Writer) error {
	c, err := connect()
	if err != nil {
		return err
	}
	list, err := c.Bots()
	if err != nil {
		return err
	}
	if err := saveProfiles(c.URL, list); err != nil {
		return err
	}
	fmt.Fprintf(w, "Cached %d bot profiles for Direct mode.\n", len(list))
	return nil
}

func saveProfiles(server string, list []bots.Bot) error {
	profiles := make([]profile, 0, len(list))
	for _, b := range list {
		profiles = append(profiles, profile{b.ID, b.Name, b.Role, b.Persona, !b.Web})
	}
	path := profilePath(server)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".profiles-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(profiles)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

// forgetDirect is for logout: nothing of these servers stays readable
// here. All that are configured, not only the selected one: they share the
// password that is removed. It reports how many turns the servers never got.
func forgetDirect(servers ...string) (lost int, err error) {
	seen := map[string]bool{"": true}
	for _, server := range servers {
		server = strings.TrimRight(server, "/") // as directServer names the files
		if seen[server] {
			continue
		}
		seen[server] = true
		store := directStore(server)
		for _, t := range store.Pending() {
			lost += len(t.Turns)
		}
		if err := os.Remove(profilePath(server)); err != nil && !os.IsNotExist(err) {
			return lost, err
		}
		if err := store.Forget(); err != nil {
			return lost, err
		}
	}
	return lost, nil
}
