package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"sync"
)

// Settings are the person's preferences that follow them to every
// client and browser: kept on the server, because a browser's own
// storage is per address and per device, and a setting changed once
// should stay changed. Nothing secret; the bots can read the file.
type Settings struct {
	// EditorKeys is how text boxes are edited: standard, vi or helix.
	EditorKeys string `json:"editor_keys"`
	// SidebarHidden: the web UI's side panel with bots and chats is
	// folded away on a wide screen, so the conversation has the width.
	SidebarHidden bool `json:"sidebar_hidden"`
	// Theme: system (follow the device), light or dark.
	Theme string `json:"theme"`
}

// settingsMu serialises read-modify-write of the one settings file.
var settingsMu sync.Mutex

func (s *Server) settingsFile() string { return filepath.Join(s.Config, "settings.json") }

// loadSettings reads the file; a missing or broken one is the defaults.
func (s *Server) loadSettings() Settings {
	set := Settings{EditorKeys: "standard", Theme: "system"}
	if data, err := os.ReadFile(s.settingsFile()); err == nil {
		_ = json.Unmarshal(data, &set)
	}
	if !validKeys(set.EditorKeys) {
		set.EditorKeys = "standard"
	}
	if !validTheme(set.Theme) {
		set.Theme = "system"
	}
	return set
}

func validTheme(t string) bool { return t == "system" || t == "light" || t == "dark" }

func validKeys(k string) bool { return k == "standard" || k == "vi" || k == "helix" }

func (s *Server) getSettings(w http.ResponseWriter, _ *http.Request) {
	settingsMu.Lock()
	defer settingsMu.Unlock()
	writeJSON(w, s.loadSettings())
}

// putSettings changes the fields that are sent and keeps the others.
func (s *Server) putSettings(w http.ResponseWriter, r *http.Request) {
	var in struct {
		EditorKeys    *string `json:"editor_keys"`
		SidebarHidden *bool   `json:"sidebar_hidden"`
		Theme         *string `json:"theme"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	settingsMu.Lock()
	defer settingsMu.Unlock()
	set := s.loadSettings()
	if in.EditorKeys != nil {
		if !validKeys(*in.EditorKeys) {
			fail(w, http.StatusBadRequest, errors.New("editor_keys is standard, vi or helix"))
			return
		}
		set.EditorKeys = *in.EditorKeys
	}
	if in.SidebarHidden != nil {
		set.SidebarHidden = *in.SidebarHidden
	}
	if in.Theme != nil {
		if !validTheme(*in.Theme) {
			fail(w, http.StatusBadRequest, errors.New("theme is system, light or dark"))
			return
		}
		set.Theme = *in.Theme
	}
	data, _ := json.Marshal(set)
	tmp := s.settingsFile() + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		fail(w, http.StatusInternalServerError, errors.New("the settings could not be saved"))
		return
	}
	if err := os.Rename(tmp, s.settingsFile()); err != nil {
		fail(w, http.StatusInternalServerError, errors.New("the settings could not be saved"))
		return
	}
	writeJSON(w, set)
}
