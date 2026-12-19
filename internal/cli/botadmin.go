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
  assistants bots avatar <bot> --generate ["prompt"] [--yes]
      a picture from a prompt (without one: the server's suggestion). The
      preview is saved to a temporary file and you are asked before it
      becomes the bot's picture; --yes uses it at once.
profile flags:
  --persona            write the persona in $EDITOR
  --persona-file path  read the persona from a file ("-": stdin)
  --model provider/id  the model of new chats
  --thinking level     off, minimal, low, medium or high
  --web=true|false     web search and reading pages
  --images, --no-images  the bot may make pictures (generate_image)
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
	images, noImages, generate         bool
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
	p.fs.BoolVar(&p.images, "images", false, "the bot may make pictures")
	p.fs.BoolVar(&p.noImages, "no-images", false, "the bot makes no pictures")
	p.fs.BoolVar(&p.generate, "generate", false, "avatar: make the picture from a prompt")
	p.fs.BoolVar(&p.yes, "yes", false, "do not ask before deleting, or before using a generated picture")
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
			// Checked here: `create` makes the bot before it sets the
			// model, and a refusal then would leave a bot nobody wanted.
			if provider, id, ok := strings.Cut(p.model, "/"); !ok || provider == "" || id == "" {
				err = usagef("--model must be written provider/id (see the model list in the chat: Alt-M)")
			}
			out["model"] = p.model
		case "thinking":
			if !slices.Contains(client.ThinkingLevels, p.thinking) {
				err = usagef("--thinking must be one of " + strings.Join(client.ThinkingLevels, ", "))
			}
			out["thinking"] = p.thinking
		case "web":
			out["web"] = p.web
		case "images":
			out["images"] = p.images
		case "no-images":
			out["images"] = !p.noImages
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
	if !botAdminWords(args[0], p, words) {
		return usagef(botAdminUsage)
	}
	c, err := connect()
	if err != nil {
		return err
	}
	if p.images && !p.noImages {
		noteImagesOff(c, stderr)
	}
	if args[0] == "create" {
		return createBot(c, p, words[0], stdin, stdout)
	}
	bot, err := oneBot(c, words[0])
	if err != nil {
		return err
	}
	switch args[0] {
	case "avatar":
		if p.generate {
			return generateAvatar(c, bot, strings.Join(words[1:], " "), p.yes, stdin, stdout)
		}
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

// botAdminWords checks the words after the flags: a bot, and for
// avatar a picture file, or with --generate an optional prompt (which
// may come unquoted, as several words).
func botAdminWords(cmd string, p *profileFlags, words []string) bool {
	switch {
	case len(words) < 1 || (p.generate && cmd != "avatar"):
		return false
	case cmd == "avatar" && p.generate:
		return true
	case cmd == "avatar":
		return len(words) == 2
	}
	return len(words) == 1
}

// noteImagesOff says, when --images was asked for, that this server
// makes no pictures: the switch is saved and has no effect there.
func noteImagesOff(c *client.Client, stderr io.Writer) {
	if info, err := c.Info(); err == nil && !info.Images.Enabled {
		fmt.Fprintln(stderr, "assistants: note: this server makes no pictures (it has no image model, or is older than 0.4.1); --images has no effect there")
	}
}

// oneBot finds the bot an admin command means. The server allows two
// bots of one name; a name that fits several is refused here, because
// `bots delete Ada` must not pick one of them by its age. The id
// always works.
func oneBot(c *client.Client, nameOrID string) (*bots.Bot, error) {
	list, err := c.Bots()
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, b := range list {
		if b.ID == nameOrID {
			return client.PickBot(list, nameOrID)
		}
		if strings.EqualFold(b.Name, nameOrID) {
			ids = append(ids, b.ID)
		}
	}
	if len(ids) > 1 {
		return nil, fmt.Errorf("%d bots are named %q: use the id (%s)", len(ids), nameOrID, strings.Join(ids, ", "))
	}
	if nameOrID == "" {
		return nil, usagef("The bot needs a name.")
	}
	return client.PickBot(list, nameOrID)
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
	made, err := c.CreateBot(client.NewBot(name))
	if err != nil {
		return err
	}
	// The rest goes in a PATCH: only what was named is sent, so the
	// server's default model and the new bot's own defaults (web and
	// the "bots" skill on) stand for everything else.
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
