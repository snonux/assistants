// Package runner is the link between the two containers of the pod.
//
// assistants-runner runs in the agent container, as the agent's uid, and
// listens on a unix socket in a volume both containers mount. assistantsd
// connects and asks for one thing per connection: start a pi process and
// pipe its stdio, or change a file in the agent's home or in the scratch
// of a temporary chat. The server never
// sends a command line: it sends a few validated fields and the runner
// builds the pi invocation itself, so a bug in the server cannot become
// an arbitrary flag on the other side.
//
// Everything in the agent container is treated as hostile, the runner
// included. It gets no secret and nothing it says is trusted: the server
// reads the home through its own read-only mount.
package runner

import (
	"errors"
	"fmt"
	"io/fs"
	"regexp"
	"slices"
)

// Request is the first line of a connection.
type Request struct {
	Op    string `json:"op"` // spawn, write, remove, rename, mkdir, convert, temp_remove, temp_wipe
	Spawn *Spawn `json:"spawn,omitempty"`
	Path  string `json:"path,omitempty"` // relative to the home, or to the scratch of Temp
	// Temp is the id of a temporary chat: write and convert then work in
	// that chat's scratch directory instead of the home, and temp_remove
	// deletes it. The server names the chat, never a directory: where
	// the scratch is, is the runner's own setting.
	Temp string `json:"temp,omitempty"`
	To   string `json:"to,omitempty"`   // rename and convert target
	Size int64  `json:"size,omitempty"` // write: bytes that follow the line
}

// Reply is the runner's first line back.
type Reply struct {
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
}

// Exit is the last record of a spawn connection, after pi's own output.
// pi's stdout is JSONL, so one more record type is all the framing the
// exit status needs.
type Exit struct {
	Type   string `json:"type"` // "runner_exit"
	Code   int    `json:"code"`
	Stderr string `json:"stderr"` // the end of pi's stderr, for the error shown to the user
}

// Spawn describes one pi process: one chat of one bot.
type Spawn struct {
	Bot          string   `json:"bot"`
	SessionFile  string   `json:"session_file,omitempty"` // base name of an existing chat's file
	SessionID    string   `json:"session_id,omitempty"`   // id for a new chat
	Model        string   `json:"model"`                  // "provider/id"
	Thinking     string   `json:"thinking,omitempty"`
	ExcludeTools []string `json:"exclude_tools,omitempty"`
	Skills       []string `json:"skills,omitempty"` // names under <config>/skills
	Web          bool     `json:"web"`
	// Images: the bot gets the generate_image tool. The server says so
	// only for a bot that may and when it has an image model.
	Images bool `json:"images,omitempty"`
	// ResearchSources is how many web calls a /deepresearch run may
	// make; 0 leaves it to the extension's default.
	ResearchSources int `json:"research_sources,omitempty"`
	// Temp marks a temporary chat: its session file is kept in the
	// runner's memory-only scratch, under the chat's id, and not in the
	// bot's sessions directory. SessionID is then always the chat's id,
	// and SessionFile is added when the chat already has a file there.
	Temp bool `json:"temp,omitempty"`
}

var (
	idRE    = regexp.MustCompile(`^[0-9a-fA-F-]{8,64}$`)
	fileRE  = regexp.MustCompile(`^[0-9A-Za-z_.-]{1,128}\.jsonl$`)
	modelRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/~-]{0,127}$`)
	nameRE  = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)
)

var thinkingLevels = []string{"", "off", "minimal", "low", "medium", "high", "xhigh", "max"}

// Validate rejects everything that is not plainly a value. Each field
// ends up as an argument of pi, so none may start with a dash or carry a
// path.
func (s *Spawn) Validate() error {
	switch {
	case !idRE.MatchString(s.Bot):
		return errors.New("bad bot id")
	case s.SessionFile != "" && !fileRE.MatchString(s.SessionFile):
		return errors.New("bad session file")
	case s.SessionID != "" && !idRE.MatchString(s.SessionID):
		return errors.New("bad session id")
	case s.Temp && s.SessionID == "":
		return errors.New("a temporary chat needs its session id")
	case !s.Temp && (s.SessionFile == "") == (s.SessionID == ""):
		return errors.New("exactly one of session file and session id is needed")
	case !modelRE.MatchString(s.Model):
		return errors.New("bad model")
	case !slices.Contains(thinkingLevels, s.Thinking):
		return errors.New("bad thinking level")
	case s.ResearchSources < 0 || s.ResearchSources > 200:
		return errors.New("bad research source limit")
	}
	for _, n := range append(slices.Clone(s.ExcludeTools), s.Skills...) {
		if !nameRE.MatchString(n) {
			return fmt.Errorf("bad name %q", n)
		}
	}
	return nil
}

// validPath accepts a clean relative path inside the home.
func validPath(p string) error {
	if p == "" || p == "." || !fs.ValidPath(p) {
		return fmt.Errorf("bad path %q", p)
	}
	return nil
}
