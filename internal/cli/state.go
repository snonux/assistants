package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
)

// lastState is what the client remembers between runs, in
// $XDG_STATE_HOME/assistants/last.json.
type lastState struct {
	// Ask maps a bot id to the chat its last `assistants ask` used, for
	// `ask -c last`.
	Ask map[string]string `json:"ask,omitempty"`
	// TUI is the bot and chat the chat screen had open.
	TUI struct {
		Bot  string `json:"bot,omitempty"`
		Chat string `json:"chat,omitempty"`
	} `json:"tui"`
	// Drafts is the unsent text of the chat screen's composer per chat
	// (chat id, or "new:<bot id>" for a chat not yet begun), so a
	// half-written message survives a restart. Mode 0600 like the rest:
	// a draft is private text.
	Drafts map[string]string `json:"drafts,omitempty"`
}

func loadState() lastState {
	var st lastState
	if data, err := os.ReadFile(stateFile()); err == nil {
		_ = json.Unmarshal(data, &st)
	}
	return st
}

// updateState loads the state, lets fn change it and saves it. Losing
// the state only costs a convenience, so failures are ignored.
func updateState(fn func(*lastState)) {
	st := loadState()
	fn(&st)
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil || os.MkdirAll(filepath.Dir(stateFile()), 0o700) != nil {
		return
	}
	tmp := stateFile() + ".tmp"
	if os.WriteFile(tmp, append(data, '\n'), 0o600) == nil {
		_ = os.Rename(tmp, stateFile())
	}
}
