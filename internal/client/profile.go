package client

import (
	"encoding/json"
	"regexp"
	"slices"
	"sort"
	"strings"

	"git.buetow.org/assistants/internal/bots"
)

// What a bot's profile can be set to. The web UI's bot editor
// (web/src/pages.ts) offers the same choices; they live here so the
// command line and the chat screen cannot drift apart.

// ThinkingLevels are the values of a bot's and a chat's "thinking".
var ThinkingLevels = []string{"off", "minimal", "low", "medium", "high"}

// Accents are the colours the editors offer for a bot.
var Accents = []string{"#4f6bed", "#0e9f8e", "#d9480f", "#b5179e", "#2f9e44", "#e0a100", "#5f3dc4", "#c2255c"}

var accentRE = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

// ValidAccent reports whether s is "#rrggbb".
func ValidAccent(s string) bool { return accentRE.MatchString(s) }

// ToolPreset is a named set of disabled tools.
type ToolPreset struct {
	ID, Label, Help string
	Disabled        []string
}

// ToolPresets are the three sets the editors offer.
var ToolPresets = []ToolPreset{
	{"full", "Everything", "Files and a shell in its own sandbox. Needed for memory, attachments and the other bots' knowledge.", []string{}},
	{"noshell", "No shell", "Reads and writes its files (memory and attachments work), runs no commands. Cannot ask the other bots.", []string{"bash"}},
	{"chat", "Chat only", "No tools: it cannot remember anything new or open attached files. Images still work.", []string{"bash", "read", "write", "edit", "grep", "find", "ls"}},
}

// PresetOf names the preset a list of disabled tools is, or "custom"
// for a set chosen through the API.
func PresetOf(disabled []string) string {
	key := sortedJoin(disabled)
	for _, p := range ToolPresets {
		if sortedJoin(p.Disabled) == key {
			return p.ID
		}
	}
	return "custom"
}

// Preset finds a preset by id.
func Preset(id string) (ToolPreset, bool) {
	for _, p := range ToolPresets {
		if p.ID == id {
			return p, true
		}
	}
	return ToolPreset{}, false
}

func sortedJoin(list []string) string {
	c := slices.Clone(list)
	sort.Strings(c)
	return strings.Join(c, ",")
}

// SetThinking sets how much the model reasons in one chat, from its
// next message on. The server answers 409 while the chat is answering
// and 400 for a word that is not a level.
func (c *Client) SetThinking(botID, chatID, level string) error {
	return c.json("PUT", "/api/bots/"+botID+"/chats/"+chatID+"/thinking", map[string]string{"thinking": level}, nil)
}

// ServerMessage is the "error" text of the server's JSON error body,
// or "" for anything else (a reverse proxy's page). The server knows
// whether a password was wrong or too many wrong ones came before it,
// so its words are shown rather than a guess.
func ServerMessage(body []byte) string {
	var e struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(body, &e) != nil {
		return ""
	}
	return e.Error
}

// Login asks the server's login route whether the password is right.
// A native client needs no session (the password travels with every
// request); the route is used for its answer: its 401 carries the
// server's own words for a refused password.
func (c *Client) Login() error {
	return c.json("POST", "/api/login", map[string]string{"token": c.token()}, nil)
}

// NewBot is the profile a bot begins with when only its name is
// given: web search, the browser and the "bots" skill on, as the web UI's form for
// a new bot starts. The server takes what it is sent as the profile (a
// missing "web" is false), so a client that sent the name alone made
// bots that could not search the web.
func NewBot(name string) bots.Bot {
	return bots.Bot{Name: name, Web: true, Browsing: bots.Browsing{Browser: true}, Skills: []string{"bots"}}
}
