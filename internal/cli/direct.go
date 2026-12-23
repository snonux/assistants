package cli

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"git.buetow.org/assistants/internal/bots"
	"git.buetow.org/assistants/internal/client"
	"git.buetow.org/assistants/internal/direct"
	"git.buetow.org/assistants/internal/tui"
	"git.buetow.org/assistants/internal/workspace"
)

const defaultDirectModel = "google/gemma-4-31b-it"

var directModelID = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.:/-]+$`)

type directSession struct {
	localDir           tui.LocalDir
	read               func(prompt string) (string, bool, error) // see converse
	shellChat          string
	files              *workspace.Workspace
	key, model, server string
	bot                bots.Bot
	turns              []client.Exchange
	synced             int
	chat, base         string
	// What the last /sync ran into and the next one may resolve: the
	// server's newest entry as shown to the user, or a deleted chat.
	expected string
	missing  bool
}

func directKey(cfg Config) (string, error) {
	if k := strings.TrimSpace(os.Getenv("OPENROUTER_API_KEY")); k != "" {
		return k, nil
	}
	if cfg.DirectKeyCmd != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		out, err := exec.CommandContext(ctx, "sh", "-c", cfg.DirectKeyCmd).Output()
		if err != nil || len(out) > 4096 {
			return "", errors.New("direct_key_cmd failed")
		}
		if k := strings.TrimSpace(string(out)); k != "" {
			return k, nil
		}
	}
	return "", errors.New("Direct mode needs OPENROUTER_API_KEY or direct_key_cmd in config.toml")
}

// Deliberately skip loadConfig: even password_cmd can depend on the server.
func newDirect(bot, model string) (*directSession, error) {
	cfg, err := readConfigFile()
	if err != nil {
		return nil, err
	}
	model = strings.TrimPrefix(first(model, cfg.DirectModel, defaultDirectModel), "openrouter/")
	if len(model) > 200 || !directModelID.MatchString(model) {
		return nil, usagef("expected an OpenRouter model such as provider/model")
	}
	s := &directSession{model: model, server: directServer(cfg), bot: bots.Bot{Name: "Assistant"}}
	if bot != "" {
		list, err := directBots(s.server)
		if err != nil {
			return nil, err
		}
		b, err := client.PickBot(list, bot)
		if err != nil {
			return nil, err
		}
		s.bot = *b
	}
	s.key, err = directKey(cfg)
	return s, err
}

func directServer(cfg Config) string {
	return strings.TrimRight(first(os.Getenv("ASSISTANTS_URL"), cfg.URL), "/")
}

func profilePath(server string) string {
	return filepath.Join(filepath.Dir(stateFile()), fmt.Sprintf("direct-%x.json", sha256.Sum256([]byte(server))))
}

func directBots(server string) ([]bots.Bot, error) {
	data, err := os.ReadFile(profilePath(server))
	if errors.Is(err, os.ErrNotExist) {
		return nil, errors.New("no cached bots for this server: run assistants direct refresh when connected or omit -b")
	}
	if err != nil {
		return nil, err
	}
	var list []bots.Bot
	if err = json.Unmarshal(data, &list); err != nil {
		return nil, err
	}
	return list, nil
}

// Cache only the fields needed for local selection, prompting and import.
func refreshDirect(w io.Writer) error {
	c, err := connect()
	if err != nil {
		return err
	}
	list, err := c.Bots()
	if err != nil {
		return err
	}
	type profile struct{ ID, Name, Persona string }
	profiles := make([]profile, 0, len(list))
	for _, b := range list {
		profiles = append(profiles, profile{b.ID, b.Name, b.Persona})
	}
	path := profilePath(c.URL)
	if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".profiles-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(profiles)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err = os.Rename(f.Name(), path); err != nil {
		return err
	}
	fmt.Fprintf(w, "Cached %d bot profiles for Direct mode.\n", len(list))
	return nil
}

func (s *directSession) answer(prompt string, timeout time.Duration, w *answerWriter) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	x := client.Exchange{ID: bots.NewID(), Prompt: prompt, Model: s.model, Sent: time.Now().UTC()}
	w.activity.show("Thinking…")
	var local *direct.Local
	if s.files != nil {
		local = &direct.Local{Files: s.files, Activity: func(label string) { w.activity.show(client.Printable(label)) }}
	}
	err := direct.Complete(ctx, s.key, s.model, s.bot.Persona, s.turns, prompt, w.delta, local)
	w.finish()
	if ctx.Err() != nil {
		err = askError(ctx.Err())
	}
	if err == nil || errors.Is(err, direct.ErrCut) {
		// A cut answer is kept too: the user has read it and may ask to go on.
		x.Answer = w.text()
		x.Finished = time.Now().UTC()
		s.turns = append(s.turns, x)
		return err
	}
	if local != nil && len(local.Changed) > 0 {
		// The failed turn is not remembered, so nobody else will say this.
		err = fmt.Errorf("%w. Laptop files were already changed: %s", err, strings.Join(local.Changed, ", "))
	}
	return err
}

func directAsk(o *askOptions, out, stderr io.Writer) error {
	if o.chat != "" || o.name != "" || len(o.files) > 0 || o.asJSONL || o.stdin != "" {
		return usagef("Direct mode accepts one text prompt, -b, -m, --timeout, --quiet, --temp, --speak and --json")
	}
	started := time.Now()
	w := directOutput(out, o.asJSON)
	s, err := newDirect(o.bot, o.model)
	if err != nil {
		if o.asJSON {
			_ = printDirectResult(out, o.bot, w, started, err)
		}
		return err
	}
	w.activity = terminalActivity(stderr, o.quiet || o.asJSON)
	err = s.answer(o.prompt, o.timeout, w)
	if o.asJSON {
		if encodeErr := printDirectResult(out, s.bot.Name, w, started, err); encodeErr != nil && err == nil {
			err = encodeErr
		}
	}
	if err != nil {
		return err
	}
	if o.speak {
		sig := make(chan os.Signal, 1)
		signal.Notify(sig, os.Interrupt)
		defer signal.Stop(sig)
		return speakAnswer(w.text(), sig)
	}
	return nil
}

// printDirectResult is the object of --json. It comes also after a failure,
// like ask through the server: a script reads the reason and the partial
// text from the same place.
func printDirectResult(out io.Writer, bot string, w *answerWriter, started time.Time, err error) error {
	result := askResult{Bot: bot, Temporary: true, Text: w.text(), Tools: []toolInfo{}, DurationMS: time.Since(started).Milliseconds()}
	result.Aborted = errors.Is(err, errTimeout) || errors.Is(err, errInterrupted)
	if err != nil && !errors.Is(err, errInterrupted) {
		result.Error = err.Error()
	}
	return json.NewEncoder(out).Encode(result)
}

// askError words the end of a context as ask through the server does.
func askError(err error) error {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return errTimeout
	case errors.Is(err, context.Canceled):
		return errInterrupted
	}
	return err
}

func directOutput(out io.Writer, asJSON bool) *answerWriter {
	if asJSON {
		return newAnswerWriter(io.Discard, nil)
	}
	if isTTY(out) {
		return newAnswerWriter(out, terminalRenderer(out))
	}
	return newAnswerWriter(out, nil)
}
