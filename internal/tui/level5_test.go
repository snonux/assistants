package tui

import (
	"bytes"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/snonux/assistants/internal/client"
)

// Tests of the form of a new bot: it has every row the editor has
// (the picture from a prompt with API level 5), changes a draft, and
// sends it with "Create bot".

// level5 makes the fake server one of level 5 that makes pictures.
func (d *driver) level5() {
	info := &client.Info{API: 5, Shares: true}
	info.Images.Enabled, info.Images.Limit = true, 20
	d.be.info = info // asked again after a picture was made
	d.send(infoMsg{info: info})
}

// formRow opens the form of the new bot again (it has a name, so the
// selection is on "Create bot") and presses Enter on a row.
func (d *driver) formRow(field string) {
	d.t.Helper()
	d.m.closeOverlay()
	d.command("/bot new")
	row := createRow
	if field != "create" {
		row = slices.Index(formRows, field)
	}
	for range d.m.pick.sel - row {
		d.key("up")
	}
	d.key("enter")
}

func TestNewBotFormHasTheRowsOfTheEditor(t *testing.T) {
	d := newDriver(t, 130)
	d.open()
	d.level5()
	d.command("/settings")
	edit := d.m.pick.items
	d.m.closeOverlay()
	d.command("/bot new")
	d.wantView("New bot", "Create bot", "the server's default", "not set")
	made := d.m.pick.items
	// Every row of the editor but the two that need the bot itself.
	for i, it := range edit[:len(edit)-2] {
		if made[i].label != it.label || made[i].value != it.value || made[i].value != formRows[i] {
			t.Errorf("row %d: new bot has %q, the editor %q", i, made[i].label, it.label)
		}
	}
	if len(made) != len(edit)-1 || made[createRow].value != "create" {
		t.Errorf("rows: %d and %d", len(made), len(edit))
	}
	d.key("enter") // Name comes first when there is none
	d.typeText("Lin")
	d.key("enter")
	d.wantView("New bot", "Lin")
	if len(d.be.patches) != 0 || len(d.be.madeBots) != 0 {
		t.Fatal("a row of the new bot's form changes the draft only")
	}
}

func TestNewBotIsCreatedWithEverythingAtOnce(t *testing.T) {
	d := newDriver(t, 130)
	d.open()
	d.level5()
	d.be.skills["cook"] = "# Cooking"
	d.be.skills["bots"] = "# Bots"
	d.command("/bot new Lin")
	d.fakeEditor(func(string) string { return "You teach cooking.\n" })
	d.formRow("persona")
	d.formRow("model") // the picker: an unavailable model first
	d.key("down")
	d.key("down")
	d.key("enter")
	d.formRow("thinking")
	d.key("down")
	d.key("down")
	d.key("enter")
	d.formRow("web")    // on by default: off
	d.formRow("images") // off by default: on
	d.formRow("skills")
	d.wantView("✓ bots", "cook")
	d.key("down")
	d.key("enter") // cook on, the list stays
	d.wantView("✓ cook")
	d.formRow("tools")
	d.key("down")
	d.key("enter")
	d.formRow("accent")
	d.key("down")
	d.key("enter")
	pic := filepath.Join(t.TempDir(), "face.png")
	var buf bytes.Buffer
	_ = png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 40, 30)))
	if err := os.WriteFile(pic, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	d.formRow("picture")
	d.wantView("Picture file for Lin")
	d.m.closeOverlay()
	// Not through the driver's 20 ms: reading and scaling the picture
	// takes longer on a busy machine.
	d.send(d.m.draftPicture(pic)())
	d.wantView("in use: face.png", "The new bot gets this picture when it is created.")
	if len(d.be.madeBots) != 0 || len(d.be.patches) != 0 || d.be.called("avatar") {
		t.Fatalf("nothing reaches the server before Create bot: %v", d.be.calls)
	}
	d.formRow("create")
	if len(d.be.madeBots) != 1 {
		t.Fatalf("created: %v", d.be.calls)
	}
	b := d.be.madeBots[0]
	if b.Name != "Lin" || b.Persona != "You teach cooking.\n" || b.Model != "mac-studio-sim/gemma4-31b" || b.Thinking != "low" || b.Web || !b.Images ||
		strings.Join(b.Skills, ",") != "bots,cook" || strings.Join(b.DisabledTools, ",") != "bash" || !client.ValidAccent(b.Accent) {
		t.Errorf("created with %+v", b)
	}
	// The picture follows, as the 256×256 PNG the server stores.
	var sent string
	for _, c := range d.be.calls {
		if strings.HasPrefix(c, "avatar b9 ") {
			sent = strings.TrimPrefix(c, "avatar b9 ")
		}
	}
	if cfg, err := png.DecodeConfig(strings.NewReader(sent)); err != nil || cfg.Width != 256 || cfg.Height != 256 {
		t.Errorf("the picture sent: %v %+v", err, cfg)
	}
	d.wantView("Lin is ready.")
	if d.m.draft != nil || d.m.botID != "b9" {
		t.Errorf("after the create: draft %v, bot %s", d.m.draft, d.m.botID)
	}
}

func TestNewBotPictureFromAPrompt(t *testing.T) {
	d := newDriver(t, 130)
	d.open()
	d.level5()
	d.command("/bot new Lin")
	d.formRow("avatar") // the suggestion is made from the draft's name
	d.wantView("Describe Lin's picture", `called "Lin".`)
	if d.be.called("draft generate") {
		t.Fatal("nothing is made before Enter on the prompt")
	}
	d.key("enter")
	d.wantView("A picture for Lin is ready", "Use", "Try again")
	if d.be.called("avatar generate") || !d.be.called("draft generate") || !d.be.called("draft preview dv1") {
		t.Fatalf("the picture is made without a bot: %v", d.be.calls)
	}
	d.key("down")
	d.key("enter") // Use: kept in the draft
	d.wantView("New bot", "a profile picture from a prompt · in use")
	if d.be.called("avatar use") || len(d.be.madeBots) != 0 {
		t.Fatalf("Use stores nothing before the bot exists: %v", d.be.calls)
	}
	d.formRow("create")
	if !d.be.called("create Lin") || !d.be.called("avatar b9 \x89PNG draft dv1") {
		t.Errorf("the bot, then its generated picture: %v", d.be.calls)
	}
}

func TestNewBotWhosePictureIsRefusedStaysCreated(t *testing.T) {
	d := newDriver(t, 130)
	d.open()
	d.level5()
	d.command("/bot new Lin")
	d.m.draft.picture, d.m.draft.from = []byte("PNG"), "face.png"
	d.be.failOn = "avatar b9"
	d.be.failWith = &client.Error{Status: 400, Message: "The avatar is not a picture.", Code: "bad_request"}
	d.key("enter") // Create bot
	if len(d.be.madeBots) != 1 || d.m.botID != "b9" || d.m.draft != nil {
		t.Fatalf("the bot is created once and opened: %v", d.be.calls)
	}
	d.wantView("Lin was created, but its picture was not saved: The avatar is not a picture.")
}

func TestNewBotKeepsItsDraftAndSaysWhatAnOldServerCannot(t *testing.T) {
	d := newDriver(t, 130)
	d.open()
	d.level3() // pictures, but not before the bot exists
	d.command("/bot new")
	for range createRow {
		d.key("down")
	}
	d.key("enter") // Create bot without a name
	d.wantView("The bot needs a name.", "New bot")
	d.key("enter") // Name: the form came back on its row
	d.typeText("Lin")
	d.key("enter")
	d.key("esc") // closed, not thrown away
	d.command("/bot new")
	d.wantView("New bot", "Lin", "Generate picture", "unavailable: the server is older than 0.5.0")
	d.formRow("avatar")
	if d.be.called("draft prompt") {
		t.Error("an old server is not asked for a picture before the bot exists")
	}
	d.m.closeOverlay()
	d.command("/bot new Zoe") // a name starts a new draft
	if d.m.draft.bot.Name != "Zoe" {
		t.Errorf("draft: %+v", d.m.draft.bot)
	}
}
