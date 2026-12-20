package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"git.buetow.org/assistants/internal/themes"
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
	// Theme: system (follow the device) or the name of a theme
	// (internal/themes; before 0.5.0 only light and dark).
	Theme string `json:"theme"`
	// ThemeLight and ThemeDark: the themes "system" uses while the
	// device is light and while it is dark.
	ThemeLight string `json:"theme_light"`
	ThemeDark  string `json:"theme_dark"`
}

// settingsMu serialises read-modify-write of the one settings file.
var settingsMu sync.Mutex

func (s *Server) settingsFile() string { return filepath.Join(s.Config, "settings.json") }

// loadSettings reads the file; a missing or broken one is the defaults.
func (s *Server) loadSettings() Settings {
	set := Settings{EditorKeys: "standard", Theme: themes.System, ThemeLight: themes.DefaultLight, ThemeDark: themes.DefaultDark}
	if data, err := os.ReadFile(s.settingsFile()); err == nil {
		_ = json.Unmarshal(data, &set)
	}
	if !validKeys(set.EditorKeys) {
		set.EditorKeys = "standard"
	}
	if !themes.Valid(set.Theme) {
		set.Theme = themes.System
	}
	if !themes.ValidFor(set.ThemeLight, "light") {
		set.ThemeLight = themes.DefaultLight
	}
	if !themes.ValidFor(set.ThemeDark, "dark") {
		set.ThemeDark = themes.DefaultDark
	}
	return set
}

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
		ThemeLight    *string `json:"theme_light"`
		ThemeDark     *string `json:"theme_dark"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	settingsMu.Lock()
	defer settingsMu.Unlock()
	set := s.loadSettings()
	if in.EditorKeys != nil {
		if !validKeys(*in.EditorKeys) {
			fail(w, http.StatusBadRequest, errors.New("Editor keys are standard, vi or helix."))
			return
		}
		set.EditorKeys = *in.EditorKeys
	}
	if in.SidebarHidden != nil {
		set.SidebarHidden = *in.SidebarHidden
	}
	if err := setThemes(&set, in.Theme, in.ThemeLight, in.ThemeDark); err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	data, _ := json.Marshal(set)
	tmp := s.settingsFile() + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		fail(w, http.StatusInternalServerError, errors.New("The settings could not be saved."))
		return
	}
	if err := os.Rename(tmp, s.settingsFile()); err != nil {
		fail(w, http.StatusInternalServerError, errors.New("The settings could not be saved."))
		return
	}
	writeJSON(w, set)
}

// setThemes takes over the theme fields that were sent. A name that is
// no theme, or a light theme for the dark (and the other way round),
// is refused in words that list what there is.
func setThemes(set *Settings, theme, light, dark *string) error {
	names := strings.Join(themes.Names(), ", ")
	if theme != nil {
		if !themes.Valid(*theme) {
			return errors.New("Theme is system or one of: " + names + ".")
		}
		set.Theme = *theme
	}
	if light != nil {
		if !themes.ValidFor(*light, "light") {
			return errors.New("Theme_light is one of the light themes of: " + names + ".")
		}
		set.ThemeLight = *light
	}
	if dark != nil {
		if !themes.ValidFor(*dark, "dark") {
			return errors.New("Theme_dark is one of the dark themes of: " + names + ".")
		}
		set.ThemeDark = *dark
	}
	return nil
}
