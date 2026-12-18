package api

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"
)

// Command is one entry of the slash command list.
type Command struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Hint        string `json:"argument_hint,omitempty"` // what to type after the name
	Source      string `json:"source"`                  // builtin, prompt, skill, extension
}

// botCommands lists a bot's slash commands from the files on the config
// volume: the builtins, the prompt templates and the bot's skills. No
// pi runs for it, so a client can fill its autocomplete for any chat,
// also one that does not exist yet, without starting a process.
func (s *Server) botCommands(w http.ResponseWriter, r *http.Request) {
	bot, err := s.Bots.Get(r.PathValue("bot"))
	if err != nil {
		fail(w, http.StatusNotFound, err)
		return
	}
	list := append([]Command{}, Builtins...)
	prompts, _ := filepath.Glob(filepath.Join(s.Config, "prompts", "*.md"))
	sort.Strings(prompts)
	for _, file := range prompts {
		meta := frontMatter(file)
		list = append(list, Command{Name: strings.TrimSuffix(filepath.Base(file), ".md"),
			Description: meta["description"], Hint: meta["argument-hint"], Source: "prompt"})
	}
	skills := slices.Clone(bot.Skills)
	sort.Strings(skills)
	for _, name := range skills {
		meta := frontMatter(filepath.Join(s.Config, "skills", name, "SKILL.md"))
		if meta == nil {
			continue // enabled in the profile, but the skill is gone
		}
		list = append(list, Command{Name: "skill:" + name, Description: meta["description"], Source: "skill"})
	}
	writeJSON(w, map[string]any{"commands": list})
}

// frontMatter reads the "key: value" lines between the --- lines at the
// top of a Markdown file. nil if the file cannot be read.
func frontMatter(file string) map[string]string {
	data, err := os.ReadFile(file)
	if err != nil {
		return nil
	}
	meta := map[string]string{}
	lines := strings.Split(string(data), "\n")
	if len(lines) == 0 || strings.TrimSpace(lines[0]) != "---" {
		return meta
	}
	for _, line := range lines[1:] {
		if strings.TrimSpace(line) == "---" {
			break
		}
		if key, value, ok := strings.Cut(line, ":"); ok {
			meta[strings.TrimSpace(key)] = strings.Trim(strings.TrimSpace(value), `"'`)
		}
	}
	return meta
}

// getCommands lists a live chat's slash commands as pi reports them:
// the same as botCommands plus what extensions register. It starts the
// chat's pi if none runs, so clients use botCommands for autocomplete.
func (s *Server) getCommands(w http.ResponseWriter, r *http.Request) {
	chat, err := s.Chats.Open(r.PathValue("bot"), r.PathValue("chat"))
	if err != nil {
		fail(w, http.StatusNotFound, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	list := append([]Command{}, Builtins...)
	if data, err := chat.Query(ctx, "get_commands"); err == nil {
		var pi struct {
			Commands []Command `json:"commands"`
		}
		_ = json.Unmarshal(data, &pi)
		list = append(list, pi.Commands...)
	}
	writeJSON(w, map[string]any{"commands": list})
}
