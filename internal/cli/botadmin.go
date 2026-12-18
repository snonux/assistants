package cli

import (
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/snonux/assistants/internal/bots"
	"github.com/snonux/assistants/internal/client"
)

const botAdminUsage = `usage:
  assistants bots create <name> [profile flags]
  assistants bots edit <bot> [--name text] [profile flags]   (no flag: the persona in $EDITOR)
  assistants bots duplicate <bot>
  assistants bots delete <bot> [--yes]
  assistants bots avatar <bot> <picture>
profile flags:
  --persona            write the persona in $EDITOR
  --persona-file path  read the persona from a file ("-": stdin)
  --model provider/id  the model of new chats
  --thinking level     off, minimal, low, medium or high
  --web=true|false     web search and reading pages
  --skills a,b         the enabled skills ("" for none)
  --tools preset       full (everything), noshell or chat (no tools)
  --accent '#rrggbb'   the bot's colour`

// isBotAdmin reports the `bots` subcommands that change something.
// They need the API: a bot's own container can read the bots' files
// but must not change a profile.
func isBotAdmin(sub string) bool {
	return slices.Contains([]string{"create", "edit", "duplicate", "delete", "avatar"}, sub)
}

// profileFlags are the fields of a bot that create and edit set.
type profileFlags struct {
	fs                                 *flag.FlagSet
	name, personaFile, model, thinking string
	skills, tools, accent              string
	web, personaEdit, yes              bool
}

func newProfileFlags(cmd string, stderr io.Writer) *profileFlags {
	p := &profileFlags{fs: flag.NewFlagSet("bots "+cmd, flag.ContinueOnError)}
	p.fs.SetOutput(stderr)
	p.fs.Usage = func() { fmt.Fprintln(stderr, botAdminUsage) }
	p.fs.StringVar(&p.name, "name", "", "the bot's name")
	p.fs.BoolVar(&p.personaEdit, "persona", false, "write the persona in $EDITOR")
	p.fs.StringVar(&p.personaFile, "persona-file", "", "read the persona from a file")
	p.fs.StringVar(&p.model, "model", "", "provider/id")
	p.fs.StringVar(&p.thinking, "thinking", "", "off, minimal, low, medium or high")
	p.fs.BoolVar(&p.web, "web", true, "web access")
	p.fs.StringVar(&p.skills, "skills", "", "comma-separated skill names")
	p.fs.StringVar(&p.tools, "tools", "", "full, noshell or chat")
	p.fs.StringVar(&p.accent, "accent", "", "#rrggbb")
	p.fs.BoolVar(&p.yes, "yes", false, "do not ask before deleting")
	return p
}

// fields builds the PATCH body from the flags that were given: a field
// that is not named stays as it is on the server. The persona is
// handled by the caller (it may need the editor).
func (p *profileFlags) fields() (map[string]any, error) {
	out := map[string]any{}
	var err error
	p.fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "name":
			out["name"] = strings.TrimSpace(p.name)
		case "model":
			out["model"] = p.model
		case "thinking":
			if !slices.Contains(client.ThinkingLevels, p.thinking) {
				err = usagef("--thinking must be one of " + strings.Join(client.ThinkingLevels, ", "))
			}
			out["thinking"] = p.thinking
		case "web":
			out["web"] = p.web
		case "skills":
			out["skills"] = splitList(p.skills)
		case "tools":
			preset, ok := client.Preset(p.tools)
			if !ok {
				err = usagef("--tools must be full, noshell or chat")
			}
			out["disabled_tools"] = preset.Disabled
		case "accent":
			if !client.ValidAccent(p.accent) {
				err = usagef("--accent must look like #4f6bed")
			}
			out["accent"] = strings.ToLower(p.accent)
		}
	})
	return out, err
}

// splitList splits "a, b" into its names; "" is the empty list (never
// nil: the server must get [] to clear the field).
func splitList(s string) []string {
	out := []string{}
	for _, part := range strings.Split(s, ",") {
		if part = strings.TrimSpace(part); part != "" {
			out = append(out, part)
		}
	}
	return out
}

// persona returns the persona the flags ask for: from a file, from
// stdin, or from $EDITOR starting with old. ok is false when no flag
// asked for one.
func (p *profileFlags) persona(old string, stdin io.Reader) (text string, ok bool, err error) {
	switch {
	case p.personaFile == "-":
		data, err := io.ReadAll(stdin)
		return string(data), true, err
	case p.personaFile != "":
		data, err := os.ReadFile(p.personaFile)
		return string(data), true, err
	case p.personaEdit:
		text, err := editText("assistants-persona-*.md", old)
		return text, true, err
	}
	return "", false, nil
}

// editText runs $EDITOR on a temporary copy of text and returns what
// was saved.
func editText(pattern, text string) (string, error) {
	tmp, err := os.CreateTemp("", pattern)
	if err != nil {
		return "", err
	}
	defer os.Remove(tmp.Name())
	_, _ = tmp.WriteString(text)
	tmp.Close()
	if err := runEditorOn(tmp.Name()); err != nil {
		return "", err
	}
	data, err := os.ReadFile(tmp.Name())
	return string(data), err
}

// runBotAdmin implements bots create|edit|duplicate|delete|avatar.
func runBotAdmin(args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	p := newProfileFlags(args[0], stderr)
	words, err := parseInterleaved(p.fs, args[1:])
	if err != nil {
		return err
	}
	if len(words) < 1 || (args[0] == "avatar") != (len(words) == 2) || len(words) > 2 {
		return usagef(botAdminUsage)
	}
	c, err := connect()
	if err != nil {
		return err
	}
	if args[0] == "create" {
		return createBot(c, p, words[0], stdin, stdout)
	}
	bot, err := c.Bot(words[0])
	if err != nil {
		return err
	}
	switch args[0] {
	case "edit":
		return editBot(c, p, bot, stdin, stdout)
	case "duplicate":
		copied, err := c.DuplicateBot(bot.ID)
		if err != nil {
			return err
		}
		fmt.Fprintf(stdout, "%s  %s\n", copied.ID, client.Printable(copied.Name))
		return nil
	case "delete":
		return deleteBot(c, p, bot, stdin, stdout)
	}
	return setAvatar(c, bot, words[1], stdout)
}

func createBot(c *client.Client, p *profileFlags, name string, stdin io.Reader, stdout io.Writer) error {
	fields, err := p.fields()
	if err != nil {
		return err
	}
	if name = strings.TrimSpace(name); name == "" {
		return usagef("The bot needs a name.")
	}
	persona, ok, err := p.persona("", stdin)
	if err != nil {
		return err
	}
	made, err := c.CreateBot(bots.Bot{Name: name})
	if err != nil {
		return err
	}
	// The rest goes in a PATCH: only what was named is sent, so the
	// server's defaults (model, web on) stand for everything else.
	delete(fields, "name")
	if ok {
		fields["persona"] = persona
	}
	if len(fields) > 0 {
		if _, err = c.PatchBot(made.ID, fields); err != nil {
			return fmt.Errorf("the bot %s was created, but its settings were not saved: %w", made.ID, err)
		}
	}
	fmt.Fprintf(stdout, "%s  %s is ready.\n", made.ID, client.Printable(made.Name))
	return nil
}

func editBot(c *client.Client, p *profileFlags, bot *bots.Bot, stdin io.Reader, stdout io.Writer) error {
	fields, err := p.fields()
	if err != nil {
		return err
	}
	if name, ok := fields["name"]; ok && name == "" {
		return usagef("The bot needs a name.")
	}
	if len(fields) == 0 && p.personaFile == "" {
		p.personaEdit = true // `bots edit Ada` alone: the persona is what one edits most
	}
	persona, ok, err := p.persona(bot.Persona, stdin)
	if err != nil {
		return err
	}
	if ok && persona != bot.Persona {
		fields["persona"] = persona
	}
	if len(fields) == 0 {
		fmt.Fprintln(stdout, "no changes")
		return nil
	}
	if _, err := c.PatchBot(bot.ID, fields); err != nil {
		return err
	}
	fmt.Fprintln(stdout, "Saved. It applies from your next message.")
	return nil
}

// deleteBot asks first unless --yes: the bot's chats and memory go to
// the trash with it, and no client can take them back out.
func deleteBot(c *client.Client, p *profileFlags, bot *bots.Bot, stdin io.Reader, stdout io.Writer) error {
	if !p.yes {
		pr := newPrompter(stdin, stdout)
		answer, err := pr.line(fmt.Sprintf("Delete %s? Its chats and its memory move to the trash on the server. [y/N]", client.Printable(bot.Name)), "")
		if err != nil && err != io.EOF {
			return err
		}
		if a := strings.ToLower(answer); a != "y" && a != "yes" {
			fmt.Fprintln(stdout, "not deleted")
			return nil
		}
	}
	if err := c.DeleteBot(bot.ID); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "Deleted %s.\n", client.Printable(bot.Name))
	return nil
}

func setAvatar(c *client.Client, bot *bots.Bot, file string, stdout io.Writer) error {
	st, err := os.Stat(file)
	if err != nil {
		return err
	}
	if st.Size() > 8<<20 {
		return fmt.Errorf("%s is larger than 8 MB", file)
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	if err := c.PutAvatar(bot.ID, data); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "%s has a new picture.\n", client.Printable(bot.Name))
	return nil
}
