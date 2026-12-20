package tui

import (
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/muesli/termenv"

	"git.buetow.org/assistants/internal/client"
	"git.buetow.org/assistants/internal/themes"
)

// The shared list of slash commands (testdata/commands.json): this
// client's table is its part of it, and every command of it runs here.

type fixtureCommand struct {
	Name    string   `json:"name"`
	Aliases []string `json:"aliases"`
	Args    string   `json:"args"`
	Group   string   `json:"group"`
	Does    string   `json:"does"`
	Level   int      `json:"level"`
	Feature string   `json:"feature"`
	Clients []string `json:"clients"`
}

func fixtureCommands(t *testing.T) []fixtureCommand {
	t.Helper()
	data, err := os.ReadFile("../../testdata/commands.json")
	if err != nil {
		t.Fatal(err)
	}
	var f struct {
		Commands []fixtureCommand `json:"commands"`
	}
	if err := json.Unmarshal(data, &f); err != nil {
		t.Fatal(err)
	}
	return f.Commands
}

func TestCommandTableIsTheSharedList(t *testing.T) {
	var want []commandSpec
	for _, c := range fixtureCommands(t) {
		if !strings.Contains(strings.Join(c.Clients, " "), "tui") {
			continue
		}
		var aliases []string
		if len(c.Aliases) > 0 {
			aliases = c.Aliases
		}
		want = append(want, commandSpec{name: c.Name, aliases: aliases, args: c.Args, group: c.Group, does: c.Does, level: c.Level, feature: c.Feature})
	}
	if !reflect.DeepEqual(commandSpecs, want) {
		t.Errorf("the table differs from testdata/commands.json:\n%+v\n%+v", commandSpecs, want)
	}
}

// Every command of the list is run by this client: none falls through
// to the bot as a message (the two the server sets, with a value, do).
func TestEveryCommandRunsHere(t *testing.T) {
	for _, c := range commandSpecs {
		d := newDriver(t, 100)
		d.open()
		d.level5()
		d.m.opts.SignOut = func() (string, error) { return "", nil }
		if _, handled := d.m.localCommand("/" + c.name); !handled {
			t.Errorf("/%s is not handled", c.name)
		}
		for _, a := range c.aliases {
			if spec, ok := findCommand(a); !ok || spec.name != c.name {
				t.Errorf("/%s does not mean /%s", a, c.name)
			}
		}
	}
	d := newDriver(t, 100)
	d.open()
	for _, text := range []string{"/effort high", "/thinking low", "/remember this", "/nonsense"} {
		if _, handled := d.m.localCommand(text); handled {
			t.Errorf("%q did not go to the server", text)
		}
	}
}

func TestCompletionListsUnavailableCommandsWithTheReason(t *testing.T) {
	d := newDriver(t, 120)
	d.open()
	d.m.info = &client.Info{API: 1}
	d.typeText("/temp")
	d.wantView("/temp", "unavailable: The server is too old for this (it needs assistants 0.4.2 or newer).")
	d.m.ta.SetValue("")
	d.typeText("/share")
	d.wantView("unavailable: The server is too old for this (it needs assistants 0.4.0 or newer).")
	d.m.ta.SetValue("")
	d.level5()
	d.m.info.Shares = false
	d.typeText("/shares")
	d.wantView("unavailable: Public links are switched off on this server.")
	d.m.ta.SetValue("")
	d.level5()
	d.typeText("/them")
	d.wantView("/theme", "The colours of this client")
}

func TestHelpListsAllCommandsAndFilters(t *testing.T) {
	d := newDriver(t, 120)
	d.open()
	d.level5()
	d.command("/help")
	d.wantView("Commands", "/new", "Start a new chat")
	if got := len(d.m.pick.items); got < len(commandSpecs)+2 {
		t.Errorf("%d rows for %d commands and the bot's own", got, len(commandSpecs))
	}
	d.typeText("public link")
	d.wantView("/share", "/shares")
	d.wantNotView("/rename")
	d.key("esc")
	d.command("/help theme")
	d.wantView("/theme [name]")
	d.wantNotView("/rename")
	d.key("enter")
	if d.m.ta.Value() != "/theme " {
		t.Errorf("the chosen command is not in the message box: %q", d.m.ta.Value())
	}
	d.m.ta.SetValue("")
	d.m.info = &client.Info{API: 1}
	d.command("/help temps")
	d.wantView("unavailable: The server is too old")
}

func TestBotCommandSwitches(t *testing.T) {
	d := newDriver(t, 100)
	d.open()
	d.be.bots[1].Role = "Nutritionist"
	d.m.bots = d.be.bots
	d.command("/bot")
	d.wantView("Switch bot", "✓ Ada", "Grace", "Nutritionist")
	d.typeText("nutri") // the filter matches the role
	d.wantNotView("✓ Ada")
	d.key("enter")
	if d.m.botID != "b2" {
		t.Fatalf("the picked bot is not open: %s", d.m.botID)
	}
	d.command("/bot ada")
	if d.m.botID != "b1" {
		t.Errorf("/bot ada: %s", d.m.botID)
	}
	d.command("/bot nutritionist")
	if d.m.botID != "b2" {
		t.Errorf("/bot by role: %s", d.m.botID)
	}
	d.command("/bot zed")
	d.wantView("no bot is called zed")
}

// The popup completes "/bot " with the bots (by name or role, the
// words switchBot takes) beside the subcommands, and Tab + Enter
// switches.
func TestBotCompletionCompletesBotNames(t *testing.T) {
	d := newDriver(t, 100)
	d.open()
	d.be.bots[1].Role = "Nutritionist"
	d.m.bots = d.be.bots
	d.typeText("/bot ")
	labels := map[string]bool{}
	for _, it := range d.m.popup {
		labels[it.label] = true
	}
	if !labels["Ada"] || !labels["Grace"] || !labels["edit"] {
		t.Errorf("the bots and the subcommands should be in the completion: %+v", d.m.popup)
	}
	d.m.ta.SetValue("/bot nut") // narrows by the role
	d.m.updatePopup()
	if len(d.m.popup) != 1 || d.m.popup[0].insert != "/bot Grace" {
		t.Fatalf("filtering by role: %+v", d.m.popup)
	}
	d.key("tab")
	d.key("enter")
	if d.m.botID != "b2" {
		t.Errorf("tab then enter did not switch the bot: %s", d.m.botID)
	}
}

// Tab again cycles through the same lines, as in a shell; typing
// anything ends the cycle.
func TestCompletionTabCycles(t *testing.T) {
	d := newDriver(t, 100)
	d.open()
	d.m.bots = d.be.bots
	d.typeText("/bot ")
	d.key("tab") // the chosen line: Ada
	if d.m.ta.Value() != "/bot Ada" {
		t.Fatalf("the first tab: %q", d.m.ta.Value())
	}
	d.key("tab") // the next bot
	if d.m.ta.Value() != "/bot Grace" {
		t.Errorf("the second tab: %q", d.m.ta.Value())
	}
	d.key("tab") // then the subcommands
	if d.m.ta.Value() != "/bot edit" {
		t.Errorf("the third tab: %q", d.m.ta.Value())
	}
	for i := 0; i < 5; i++ {
		d.key("tab") // new, duplicate, delete, avatar... and round again
	}
	if d.m.ta.Value() != "/bot Ada" {
		t.Errorf("the cycle did not wrap: %q", d.m.ta.Value())
	}
	d.key("backspace")
	d.key("tab") // typed on: the cycle is over, the first line again
	if d.m.ta.Value() != "/bot Ada" {
		t.Errorf("after typing, the first line should come again: %q", d.m.ta.Value())
	}
}

// After Tab completes a command that takes an argument, the popup is
// often empty while the cycle is still active. Down and Up used to
// divide by that empty list and panic the client.
func TestCompletionArrowsAfterTabWithEmptyPopup(t *testing.T) {
	for _, key := range []string{"down", "up", "ctrl+p", "ctrl+n"} {
		t.Run(key, func(t *testing.T) {
			d := newDriver(t, 100)
			d.open()
			d.typeText("/rename")
			d.key("tab")
			if d.m.ta.Value() != "/rename " {
				t.Fatalf("tab: %q", d.m.ta.Value())
			}
			if len(d.m.popup) != 0 || d.m.cycle == nil {
				t.Fatalf("want empty popup and a live cycle, popup=%d cycle=%v", len(d.m.popup), d.m.cycle != nil)
			}
			d.key(key) // must not panic
			if key != "ctrl+n" && d.m.ta.Value() != "/rename " {
				t.Errorf("%s changed the composer: %q", key, d.m.ta.Value())
			}
		})
	}
}

// Down and Up still move the highlighted completion when the popup
// has lines.
func TestCompletionPopupArrowsMoveSelection(t *testing.T) {
	d := newDriver(t, 100)
	d.open()
	d.typeText("/")
	if len(d.m.popup) < 2 {
		t.Fatalf("need at least two completions: %+v", d.m.popup)
	}
	d.key("down")
	if d.m.popupSel != 1 {
		t.Errorf("down should move the popup selection, got %d", d.m.popupSel)
	}
	d.key("up")
	if d.m.popupSel != 0 {
		t.Errorf("up should move the popup selection back, got %d", d.m.popupSel)
	}
}

func TestNewCommands(t *testing.T) {
	d := newDriver(t, 100)
	d.open()
	d.level5()
	d.command("/settings")
	d.wantView("Persona", "Accent")
	d.key("esc")
	d.command("/newbot Lin")
	d.wantView("Create bot")
	d.key("esc")
	d.command("/rename Coffee notes")
	if !d.be.called("rename b1/c1=Coffee notes") {
		t.Errorf("no rename: %v", d.be.calls)
	}
	d.command("/search espresso")
	if d.m.mode != modeSearch || d.m.input.Value() != "espresso" {
		t.Errorf("/search did not open the search with the words: %v %q", d.m.mode, d.m.input.Value())
	}
	d.key("esc")
	shown := d.m.sidebarVisible()
	d.command("/sidebar")
	if d.m.sidebarVisible() == shown {
		t.Error("/sidebar did not toggle the panel")
	}
	d.command("/about")
	d.wantView("assistants ", "API level 5")
	d.command("/shortcuts")
	d.wantView("Keys")
	d.key("x")
	d.command("/effort")
	d.wantView("Thinking in this chat")
	d.key("esc")
	d.command("/delete") // the other name of /clear
	if len(d.be.deleted) != 1 || d.be.deleted[0] != "b1/c1" {
		t.Errorf("/delete did not clear the chat: %v", d.be.deleted)
	}
}

func TestLogoutForgetsThePasswordAndQuits(t *testing.T) {
	d := newDriver(t, 100)
	d.open()
	d.command("/logout")
	d.wantView("assistants logout") // this run cannot: it says how
	d.m.opts.SignOut = func() (string, error) { return "Signed out.\n", nil }
	d.command("/logout")
	if !d.quitted() || d.m.quitNote != "Signed out.\n" {
		t.Errorf("quit %v, note %q", d.quitted(), d.m.quitNote)
	}
}

// ---- themes ----

func TestThemeCommand(t *testing.T) {
	d := newDriver(t, 100)
	d.open()
	var saved []string
	d.m.opts.SaveTheme = func(theme, light, dark string) error { saved = []string{theme, light, dark}; return nil }
	d.command("/theme cyber")
	d.wantView("theme: Cyber")
	if d.m.opts.Theme != "cyber" || !reflect.DeepEqual(saved, []string{"cyber", "light", "dark"}) {
		t.Errorf("theme %q, saved %v", d.m.opts.Theme, saved)
	}
	d.command("/theme system paper midnight")
	d.wantView("theme: System (Paper / Midnight)")
	if d.m.opts.Theme != "system" || d.m.opts.ThemeDark != "midnight" {
		t.Errorf("system with two themes: %+v", d.m.themeChoice())
	}
	d.command("/theme neon")
	d.wantView(`There is no theme "neon"`)
	d.command("/theme system light dark")
	// The default is the look of before there were themes: the
	// terminal's own colours, nothing painted.
	if !d.m.themeChoice().Plain() || d.m.paintBg != "" || !reflect.DeepEqual(d.m.st, newStyles(true)) {
		t.Errorf("the default theme is not the look of before: %+v", d.m.themeChoice())
	}
}

func TestThemePickerPreviewsAndEscRestores(t *testing.T) {
	d := newDriver(t, 100)
	d.open()
	d.command("/theme polar")
	d.command("/theme")
	d.wantView("Theme", "System", "Solarized Dark", "✓ Polar")
	d.key("down") // Ember, tried on
	if d.m.opts.Theme != "ember" {
		t.Errorf("moving did not try the theme on: %q", d.m.opts.Theme)
	}
	d.key("esc")
	if d.m.opts.Theme != "polar" || d.m.mode != modeChat {
		t.Errorf("Esc did not put the theme back: %q", d.m.opts.Theme)
	}
	saved := ""
	d.m.opts.SaveTheme = func(theme, _, _ string) error { saved = theme; return nil }
	d.command("/theme")
	d.key("up") // Amber CRT
	d.key("enter")
	if d.m.opts.Theme != "amber-crt" || saved != "amber-crt" {
		t.Errorf("Enter did not keep the theme: %q, saved %q", d.m.opts.Theme, saved)
	}
}

func TestThemePaintsEveryRow(t *testing.T) {
	cyber, _ := themes.Find("cyber")
	fg, bg := baseSGR(cyber, termenv.TrueColor)
	if fg != "\x1b[38;2;233;230;255m" || bg != "\x1b[48;2;8;6;15m" {
		t.Errorf("true colour: %q %q", fg, bg)
	}
	out := paint("a\x1b[0mb\nc", fg, bg, 4, 3)
	rows := strings.Split(out, "\n")
	if len(rows) != 3 {
		t.Fatalf("%d rows for a screen of 3", len(rows))
	}
	if rows[0] != fg+bg+"a\x1b[0m"+fg+bg+"b  \x1b[0m" {
		t.Errorf("a reset inside a row must set the base again, and the row is filled: %q", rows[0])
	}
	if rows[2] != fg+bg+"    \x1b[0m" {
		t.Errorf("an empty row is painted too: %q", rows[2])
	}
	// 256 colours: the nearest of the palette, not an escape the
	// terminal cannot read.
	fg, bg = baseSGR(cyber, termenv.ANSI256)
	if !strings.HasPrefix(fg, "\x1b[38;5;") || !strings.HasPrefix(bg, "\x1b[48;5;") {
		t.Errorf("256 colours: %q %q", fg, bg)
	}
	// NO_COLOR: nothing is painted.
	if fg, bg = baseSGR(cyber, termenv.Ascii); fg != "" || bg != "" {
		t.Errorf("no colour: %q %q", fg, bg)
	}
	if got := paint("a\nb", "", "", 10, 5); got != "a\nb" {
		t.Errorf("without a base the screen is left alone: %q", got)
	}
}

func TestThemeFromTheConfigAppliesAtStart(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	m := New(Options{Backend: newBackend(), Dark: true, Theme: "paper"})
	if m.opts.Dark || !m.termDark {
		t.Errorf("a light theme on a dark terminal: Markdown dark %v, terminal dark %v", m.opts.Dark, m.termDark)
	}
	if m.paintBg != "" {
		t.Errorf("NO_COLOR painted: %q", m.paintBg)
	}
}

// ---- the bot's role ----

func TestBotRoleIsShownWithTheName(t *testing.T) {
	d := newDriver(t, 120)
	d.be.bots[0].Role = "Nutritionist"
	d.open()
	d.level5()
	d.wantView("Ada · Nutritionist") // the list of bots and the status line
	if got := botLabel("Dr. Lagos", ""); got != "Dr. Lagos" {
		t.Errorf("a bot without a role is its name: %q", got)
	}
	if got := botLabel("Dr. Lagos", "Nutritionist"); got != "Dr. Lagos · Nutritionist" {
		t.Errorf("label: %q", got)
	}
	d.command("/settings")
	d.wantView("Role", "Nutritionist")
	d.key("down")
	d.key("enter")
	d.wantView("Role (optional)", "e.g. Nutritionist")
	for range "Nutritionist" {
		d.key("backspace")
	}
	d.key("enter") // emptied: the role is cleared, the name stays
	if role, ok := lastPatch(d)["role"]; !ok || role != "" {
		t.Errorf("clearing the role: %v", lastPatch(d))
	}
}

// A server before 0.5.0 would drop the role: the row says so and
// nothing is sent.
func TestBotRoleNeedsLevel5(t *testing.T) {
	d := newDriver(t, 130)
	d.open()
	d.level3()
	d.command("/settings")
	d.wantView("Role", "unavailable: the server is older than 0.5.0: it keeps no roles")
	d.key("down")
	d.key("enter")
	if len(d.be.patches) != 0 {
		t.Errorf("a role was sent to a server that keeps none: %v", d.be.patches)
	}
}

// ---- where a model is hosted ----

func TestModelListsSayWhereAModelIsHosted(t *testing.T) {
	d := newDriver(t, 130)
	d.be.models[0].Provider = "ollama" // an older server: the line is made here
	d.be.models[2].Hosted, d.be.models[2].HostedShort = "Local Mac, in the room", "Local Mac"
	d.be.models[2].Host = client.Host{ID: "mac", Label: "Local Mac", Short: "Local Mac", Kind: "local"}
	d.send(modelsMsg{models: d.be.models})
	d.open()
	d.wantView("gemma4 31B · Ollama") // the status line: the model in use
	d.command("/model")
	d.wantView("Ollama API · text only", "Local Mac, in the room", "unavailable: no key for other")
	d.key("esc")
	d.command("/settings")
	d.wantView("gemma4 31B · Ollama (new chats")
	d.key("esc")
	d.typeText("/model sim")
	d.wantView("gemma4 31B (sim) · Local Mac")
}

// docs/commands.md is the page people read: it names every command of
// the shared list, with its other names, and every theme.
func TestCommandsPageListsEverything(t *testing.T) {
	data, err := os.ReadFile("../../docs/commands.md")
	if err != nil {
		t.Fatal(err)
	}
	page := string(data)
	for _, c := range fixtureCommands(t) {
		if !strings.Contains(page, "| `/"+c.Name) {
			t.Errorf("docs/commands.md lacks /%s", c.Name)
		}
		for _, a := range c.Aliases {
			if !strings.Contains(page, "`/"+a+"`") {
				t.Errorf("docs/commands.md lacks /%s, the other name of /%s", a, c.Name)
			}
		}
	}
	for _, name := range themes.Names() {
		if !strings.Contains(page, "`"+name+"`") {
			t.Errorf("docs/commands.md lacks the theme %s", name)
		}
	}
}

func TestCompletionEnterAfterTabWithEmptyPopup(t *testing.T) {
	d := newDriver(t, 100)
	d.open()
	d.typeText("/rename")
	d.key("tab")
	if d.m.ta.Value() != "/rename " || len(d.m.popup) != 0 || d.m.cycle == nil {
		t.Fatalf("want a completed argument command and empty popup: %q, %d suggestions", d.m.ta.Value(), len(d.m.popup))
	}
	d.key("enter")
	if d.m.cycle != nil {
		t.Fatal("Enter should end the completion cycle")
	}
}
