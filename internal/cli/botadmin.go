package cli

import (
	"encoding/json"
	"errors"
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
  --role text          what the bot is to you, e.g. Nutritionist: shown beside
                       its name and told to the bot ("" for none)
  --persona            write the persona in $EDITOR
  --persona-file path  read the persona from a file ("-": stdin)
  --model provider/id  the model of new chats
  --thinking level     off, minimal, low, medium or high
  --web=true|false     web search and reading pages
  --images, --no-images  the bot may make pictures (generate_image)
  --browser on|off     a headless browser: open pages, click, fill forms, download
  --browser-submit p   what it may send without asking you: ask (every time),
                       allow-domains (the listed domains) or allow-all (anything, to any site)
  --browser-domains a.org,b.org   the domains of allow-domains ("" for none)
  --vault-entries Label,…   the saved logins the bot may use, by label or id
                       ("" for none; see assistants vault)
  --skills a,b         the enabled skills ("" for none)
  --tools preset       full (everything), noshell or chat (no tools)
  --accent '#rrggbb'   the bot's colour
  --avatar picture     the profile picture, from a file
  --avatar-prompt text the profile picture, made from a prompt ("": the
                       server's suggestion); asks before using it unless --yes
      create makes the bot first and then sets the picture; when the
      picture fails the bot stays and the error says so.`

// isBotAdmin reports the `bots` subcommands that change something.
// They need the API: a bot's own container can read the bots' files
// but must not change a profile.
func isBotAdmin(sub string) bool {
	return slices.Contains([]string{"create", "edit", "duplicate", "delete", "avatar"}, sub)
}

// profileFlags are the fields of a bot that create and edit set.
type profileFlags struct {
	stderr                                   io.Writer // for a warning that is not a refusal
	fs                                       *flag.FlagSet
	name, role, personaFile, model, thinking string
	skills, tools, accent                    string
	browser, browserSubmit                   string // on|off; ask|allow-domains|allow-all
	browserDomains, vaultEntries             string // comma-separated
	avatar, avatarPrompt                     string
	web, personaEdit, yes                    bool
	images, noImages, generate               bool
}

func newProfileFlags(cmd string, stderr io.Writer) *profileFlags {
	p := &profileFlags{stderr: stderr, fs: flag.NewFlagSet("bots "+cmd, flag.ContinueOnError)}
	p.fs.SetOutput(stderr)
	p.fs.Usage = func() { fmt.Fprintln(stderr, botAdminUsage) }
	p.fs.StringVar(&p.name, "name", "", "the bot's name")
	p.fs.StringVar(&p.role, "role", "", "what the bot is to you, e.g. Nutritionist (\"\" for none)")
	p.fs.BoolVar(&p.personaEdit, "persona", false, "write the persona in $EDITOR")
	p.fs.StringVar(&p.personaFile, "persona-file", "", "read the persona from a file")
	p.fs.StringVar(&p.model, "model", "", "provider/id")
	p.fs.StringVar(&p.thinking, "thinking", "", "off, minimal, low, medium or high")
	p.fs.BoolVar(&p.web, "web", true, "web access")
	p.fs.StringVar(&p.skills, "skills", "", "comma-separated skill names")
	p.fs.StringVar(&p.tools, "tools", "", "full, noshell or chat")
	p.fs.StringVar(&p.accent, "accent", "", "#rrggbb")
	p.fs.StringVar(&p.browser, "browser", "", "on or off: a headless browser")
	p.fs.StringVar(&p.browserSubmit, "browser-submit", "", "ask, allow-domains or allow-all")
	p.fs.StringVar(&p.browserDomains, "browser-domains", "", "comma-separated host names for allow-domains")
	p.fs.StringVar(&p.vaultEntries, "vault-entries", "", "comma-separated labels or ids of saved logins")
	p.fs.BoolVar(&p.images, "images", false, "the bot may make pictures")
	p.fs.BoolVar(&p.noImages, "no-images", false, "the bot makes no pictures")
	p.fs.StringVar(&p.avatar, "avatar", "", "create, edit: the profile picture, a file")
	p.fs.StringVar(&p.avatarPrompt, "avatar-prompt", "", "create, edit: the profile picture, from a prompt")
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
		case "role":
			out["role"] = strings.TrimSpace(p.role) // "" clears it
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
		case "browser", "browser-submit", "browser-domains":
			if e := p.browserField(f.Name, out); e != nil {
				err = e
			}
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

// browserField puts one of the browser flags into the PATCH body.
// (--vault-entries needs the server to turn labels into ids: see
// browseFields.)
func (p *profileFlags) browserField(name string, out map[string]any) error {
	switch name {
	case "browser":
		if p.browser != "on" && p.browser != "off" {
			return usagef("--browser must be on or off")
		}
		out["browser"] = p.browser == "on"
	case "browser-submit":
		if !slices.ContainsFunc(client.SubmitPolicies, func(s struct{ ID, Label, Help string }) bool { return s.ID == p.browserSubmit }) {
			return usagef("--browser-submit must be ask, allow-domains or allow-all")
		}
		out["browser_submit"] = p.browserSubmit
	case "browser-domains":
		out["browser_domains"] = splitList(p.browserDomains)
	}
	return nil
}

// browseFields checks the browser flags against the server and adds
// the saved logins by id. A server before 0.5.0 would take the fields
// and drop them without a word, and one without a browser would keep
// a switch that does nothing: both are refused here with the reason.
func (p *profileFlags) browseFields(c *client.Client, fields map[string]any) error {
	asked := ""
	p.fs.Visit(func(f *flag.Flag) {
		if asked == "" && slices.Contains([]string{"browser", "browser-submit", "browser-domains", "vault-entries"}, f.Name) {
			asked = "--" + f.Name
		}
	})
	if asked == "" {
		return nil
	}
	info, err := c.Info()
	if err != nil {
		return err
	}
	if !info.Supports(6) {
		return fmt.Errorf("%s: %w", asked, client.ErrTooOld6)
	}
	if on, _ := fields["browser"].(bool); on && info.BrowserOff() != "" {
		return errors.New("--browser on: " + info.BrowserOff())
	}
	if fields["browser_submit"] == bots.SubmitAllowAll {
		fmt.Fprintln(p.stderr, "assistants: warning:", client.AllowAllWarning)
	}
	return p.vaultField(c, info, fields)
}

// vaultField turns --vault-entries into the ids the profile keeps.
func (p *profileFlags) vaultField(c *client.Client, info *client.Info, fields map[string]any) error {
	given := false
	p.fs.Visit(func(f *flag.Flag) { given = given || f.Name == "vault-entries" })
	if !given {
		return nil
	}
	ids := []string{}
	if names := splitList(p.vaultEntries); len(names) > 0 {
		if off := info.VaultOff(); off != "" {
			return errors.New("--vault-entries: " + off)
		}
		list, err := c.Vault()
		if err != nil {
			return err
		}
		for _, name := range names {
			entry, err := client.PickVaultEntry(list, name)
			if err != nil {
				return fmt.Errorf("--vault-entries: %w (see assistants vault)", err)
			}
			ids = append(ids, entry.ID)
		}
	}
	fields["vault"] = ids
	return nil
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

// canRole refuses --role on a server that keeps no roles (before
// 0.5.0): it would take the request, drop the role and say nothing.
func canRole(c *client.Client, fields map[string]any) error {
	if _, asked := fields["role"]; !asked {
		return nil
	}
	info, err := c.Info()
	if err != nil {
		return err
	}
	if !info.Supports(5) {
		return fmt.Errorf("--role: %w", client.ErrTooOld5)
	}
	return nil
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

// createBot makes the bot with all its settings in one request: what
// was named by a flag, and for the rest the new bot's own defaults
// (web and the "bots" skill on) and the server's (its default model).
// The picture, if one was asked for, follows.
func createBot(c *client.Client, p *profileFlags, name string, stdin io.Reader, stdout io.Writer) error {
	fields, err := p.fields()
	if err != nil {
		return err
	}
	if name = strings.TrimSpace(name); name == "" {
		return usagef("The bot needs a name.")
	}
	if err := canRole(c, fields); err != nil {
		return err
	}
	if err := p.browseFields(c, fields); err != nil {
		return err
	}
	// Before anything is made: a picture that cannot be set must not
	// leave a bot nobody wanted in that form.
	pic, err := p.picture(c)
	if err != nil {
		return err
	}
	if persona, ok, err := p.persona("", stdin); err != nil {
		return err
	} else if ok {
		fields["persona"] = persona
	}
	delete(fields, "name")
	profile := client.NewBot(name)
	if err := applyFields(&profile, fields); err != nil {
		return err
	}
	made, err := c.CreateBot(profile)
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "%s  %s is ready.\n", made.ID, client.Printable(made.Name))
	if err := pic.set(c, made, p.yes, stdin, stdout); err != nil {
		return fmt.Errorf("the bot %s was created, but its picture was not set: %w", made.ID, err)
	}
	return nil
}

// applyFields changes a profile by the fields a PATCH would carry.
func applyFields(b *bots.Bot, fields map[string]any) error {
	data, err := json.Marshal(fields)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, b)
}

// picture is the profile picture --avatar or --avatar-prompt ask for.
type picture struct {
	data     []byte // --avatar: the file
	generate bool   // --avatar-prompt
	prompt   string // "": the server's suggestion
}

// picture reads and checks what the flags ask for, before the command
// changes anything: the file must be a picture the server would take,
// and a prompt needs a server that makes pictures.
func (p *profileFlags) picture(c *client.Client) (picture, error) {
	var pic picture
	var err error
	p.fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "avatar":
			if pic.data, err = readAvatar(p.avatar); err == nil {
				_, err = bots.AvatarPNG(pic.data)
			}
		case "avatar-prompt":
			pic.generate, pic.prompt = true, p.avatarPrompt
		}
	})
	switch {
	case err != nil:
		return pic, err
	case pic.generate && pic.data != nil:
		return pic, usagef("--avatar and --avatar-prompt are two ways to one picture: give one")
	case pic.generate:
		return pic, canGenerate(c)
	}
	return pic, nil
}

// set gives the bot the picture; without one asked for it does nothing.
func (pic picture) set(c *client.Client, bot *bots.Bot, yes bool, stdin io.Reader, stdout io.Writer) error {
	switch {
	case pic.generate:
		return generateAvatar(c, bot, pic.prompt, yes, stdin, stdout)
	case pic.data != nil:
		if err := c.PutAvatar(bot.ID, pic.data); err != nil {
			return err
		}
		fmt.Fprintf(stdout, "%s has a new picture.\n", client.Printable(bot.Name))
	}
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
	if err := canRole(c, fields); err != nil {
		return err
	}
	if err := p.browseFields(c, fields); err != nil {
		return err
	}
	pic, err := p.picture(c)
	if err != nil {
		return err
	}
	hasPicture := pic.generate || pic.data != nil
	if len(fields) == 0 && p.personaFile == "" && !hasPicture {
		p.personaEdit = true // `bots edit Ada` alone: the persona is what one edits most
	}
	persona, ok, err := p.persona(bot.Persona, stdin)
	if err != nil {
		return err
	}
	if ok && persona != bot.Persona {
		fields["persona"] = persona
	}
	switch {
	case len(fields) > 0:
		if _, err := c.PatchBot(bot.ID, fields); err != nil {
			return err
		}
		fmt.Fprintln(stdout, "Saved. It applies from your next message.")
	case !hasPicture:
		fmt.Fprintln(stdout, "no changes")
	}
	return pic.set(c, bot, p.yes, stdin, stdout)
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

// readAvatar reads a picture file; the server takes up to 8 MB.
func readAvatar(file string) ([]byte, error) {
	st, err := os.Stat(file)
	if err != nil {
		return nil, err
	}
	if st.Size() > bots.AvatarMaxBytes {
		return nil, fmt.Errorf("%s is larger than 8 MB", file)
	}
	return os.ReadFile(file)
}

func setAvatar(c *client.Client, bot *bots.Bot, file string, stdout io.Writer) error {
	data, err := readAvatar(file)
	if err != nil {
		return err
	}
	if err := c.PutAvatar(bot.ID, data); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "%s has a new picture.\n", client.Printable(bot.Name))
	return nil
}
