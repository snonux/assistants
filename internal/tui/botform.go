package tui

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"git.buetow.org/assistants/internal/bots"
	"git.buetow.org/assistants/internal/client"
)

// /bot: create, edit, duplicate and delete bots without leaving the
// chat. The form is a list of the profile's fields, the same list for
// a bot that exists and for one that is being made (/bot new), so the
// two cannot drift apart. On a bot that exists Enter on a row changes
// that field and saves it at once (there is no Save step to forget);
// on a new one the rows change a draft that only this screen holds,
// and the last row, "Create bot", sends it. `assistants bots
// create|edit|…` does the same from a shell.

// botForm is the bot the form shows: by its id, or "" for the bot that
// is being made (Model.draft).
type botForm struct {
	id  string
	row int // the row to come back to after a save
}

// botDraft is a bot that is being made. Nothing of it is on the server
// before "Create bot".
type botDraft struct {
	bot bots.Bot
	// picture is its profile picture so far, as a 256×256 PNG (a file,
	// or a generated preview): there is no bot to store it on yet, so
	// it is sent right after the bot is created. from says where it
	// came from, for the form's rows.
	picture []byte
	from    string
}

// fromPrompt is botDraft.from for a generated picture.
const fromPrompt = "prompt"

const botUsage = "usage: /bot [name] switches · /bot edit | new [name] | duplicate | delete | avatar <path>"

// botCommand is /bot and its subcommands, for the open bot.
func (m *Model) botCommand(arg string) tea.Cmd {
	sub, rest, _ := strings.Cut(arg, " ")
	rest = strings.TrimSpace(rest)
	b := m.bot()
	if b == nil && sub != "new" && sub != "" {
		return m.setNotify("no bot is open", noticeTime)
	}
	switch sub {
	case "":
		return m.pickBot() // as in the other clients: /bot switches
	case "edit":
		m.openBotForm(b.ID, 0)
		return nil
	case "new":
		m.newBotForm(rest)
		return nil
	case "duplicate":
		id := b.ID
		return m.do("duplicate", func() (func() tea.Cmd, error) {
			made, err := m.be.DuplicateBot(id)
			return func() tea.Cmd {
				return m.botMade(made, made.Name+" is ready: the profile and the picture, not the chats or the memory.")
			}, err
		})
	case "delete":
		return m.confirmDeleteBot(*b)
	case "avatar":
		return m.setAvatar(*b, m.localDir.Path(rest), nil)
	}
	return m.switchBot(arg) // not a subcommand: a bot's name or role
}

// newBotForm opens the form on a bot that is being made. With a name
// a new draft begins, and the selection is on "Create bot": Enter
// makes the bot as it stands, the rows above change it first. Without
// a name the form comes back to the draft that was begun (Esc does
// not throw it away), or starts an empty one on its Name row.
func (m *Model) newBotForm(name string) {
	if name != "" || m.draft == nil {
		m.draft = &botDraft{bot: client.NewBot(name)}
	}
	row := createRow
	if m.draft.bot.Name == "" {
		row = 0
	}
	m.openBotForm("", row)
}

// createDraft is Enter on "Create bot": the bot with all its settings
// in one request, then its picture. The two are two requests; when
// the second fails the bot exists all the same, and the notice says
// that it has no picture and where to set it.
func (m *Model) createDraft() tea.Cmd {
	d := m.draft
	if d == nil {
		return nil
	}
	if strings.TrimSpace(d.bot.Name) == "" {
		m.openBotForm("", 0)
		return m.setNotify("The bot needs a name.", noticeTime)
	}
	m.closeOverlay()
	be := m.be
	return m.do("create the bot", func() (func() tea.Cmd, error) {
		made, err := be.CreateBot(d.bot)
		if err != nil {
			return nil, err // the draft stays: /bot new comes back to it
		}
		var pictureErr error
		if len(d.picture) > 0 {
			pictureErr = be.PutAvatar(made.ID, d.picture)
		}
		return func() tea.Cmd {
			m.draft = nil
			note := made.Name + " is ready. /bot edits it."
			if pictureErr != nil {
				note = made.Name + " was created, but its picture was not saved: " + errText(pictureErr) + " — /bot sets it."
			}
			return m.botMade(made, note)
		}, nil
	})
}

// botMade shows a new bot at once (the list is reloaded behind it) and
// opens a chat with it.
func (m *Model) botMade(made *bots.Bot, note string) tea.Cmd {
	m.bots = append([]client.BotSummary{{Bot: *made}}, m.bots...)
	m.noBots = false
	return tea.Batch(m.openChat(made.ID, ""), m.loadBots(false), m.setNotify(note, noticeTime))
}

func (m *Model) confirmDeleteBot(b client.BotSummary) tea.Cmd {
	m.openConfirm("Delete "+b.Name+"?", "Its chats and its memory move to the trash on the server. They no longer show up here.", func() tea.Cmd {
		return m.do("delete the bot", func() (func() tea.Cmd, error) {
			err := m.be.DeleteBot(b.ID)
			return func() tea.Cmd { return m.botDeleted(b) }, err
		})
	})
	return nil
}

// botDeleted leaves the deleted bot: for another bot's chat, or for
// the "no bots" screen when it was the last one.
func (m *Model) botDeleted(b client.BotSummary) tea.Cmd {
	m.bots = slices.DeleteFunc(m.bots, func(x client.BotSummary) bool { return x.ID == b.ID })
	if len(m.bots) == 0 {
		m.stopShell(textShellLeft)
		m.closeConn()
		m.gen++
		m.botID, m.chatID, m.noBots = "", "", true
		return m.loadBots(true)
	}
	next := m.bots[0]
	return tea.Batch(m.openChat(next.ID, m.continueChat(next)), m.setNotify("Deleted "+b.Name+".", noticeTime))
}

// readPicture reads a picture file for an avatar; the server takes up
// to 8 MB.
func readPicture(path string) ([]byte, error) {
	st, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if st.Size() > bots.AvatarMaxBytes {
		return nil, errors.New("the picture is larger than 8 MB")
	}
	return os.ReadFile(path)
}

// setAvatar uploads a picture as the bot's avatar. The terminal cannot
// show it; the other clients do. then, when set, runs afterwards (the
// form opens again).
func (m *Model) setAvatar(b client.BotSummary, path string, then func()) tea.Cmd {
	if path == "" {
		return m.setNotify("usage: /bot avatar <picture>", noticeTime)
	}
	return m.do("picture", func() (func() tea.Cmd, error) {
		data, err := readPicture(path)
		if err != nil {
			return nil, err
		}
		err = m.be.PutAvatar(b.ID, data)
		return func() tea.Cmd {
			if then != nil {
				then()
			}
			return m.setNotify(b.Name+" has a new picture.", noticeTime)
		}, err
	})
}

// draftPicture takes a picture file for the bot that is being made.
// It is checked and cut to the stored form here (as the server would
// do), so a file that is no picture is refused now and not after the
// bot was created.
func (m *Model) draftPicture(path string) tea.Cmd {
	return m.do("picture", func() (func() tea.Cmd, error) {
		data, err := readPicture(path)
		if err != nil {
			return nil, err
		}
		png, err := bots.AvatarPNG(data)
		return func() tea.Cmd {
			if m.draft == nil {
				return nil
			}
			m.draft.picture, m.draft.from = png, filepath.Base(path)
			m.openBotForm("", slices.Index(formRows, "picture"))
			return m.setNotify(textDraftPicture, noticeTime)
		}, err
	})
}

const textDraftPicture = "The new bot gets this picture when it is created."

// askPictureFile is Enter on "Picture from a file": the path of a
// picture on this machine.
func (m *Model) askPictureFile(id string) {
	back := func() { m.openBotForm(id, slices.Index(formRows, "picture")) }
	m.openAsk("Picture file for "+m.formName(id)+" (PNG, JPEG, GIF or WebP, up to 8 MB)", "Enter uses it · Esc cancels", "", false, func(path string) tea.Cmd {
		path = m.localDir.Path(strings.TrimSpace(path))
		switch b, ok := m.botByID(id); {
		case path == "":
			back()
			return nil
		case id == "":
			return m.draftPicture(path)
		case ok:
			return m.setAvatar(b, path, back)
		}
		return nil
	})
}

// formBot is the bot a form is about: the draft for "", else the bot
// of that id.
func (m *Model) formBot(id string) (bots.Bot, bool) {
	if id == "" {
		if m.draft == nil {
			return bots.Bot{}, false
		}
		return m.draft.bot, true
	}
	b, ok := m.botByID(id)
	return b.Bot, ok
}

// formName names the form's bot in a title.
func (m *Model) formName(id string) string {
	if b, ok := m.formBot(id); ok && strings.TrimSpace(b.Name) != "" {
		return b.Name
	}
	if id == "" {
		return "the new bot"
	}
	return "this bot"
}

// openBotForm shows the profile of a bot ("": the one being made) as
// rows to change.
func (m *Model) openBotForm(id string, row int) {
	b, ok := m.formBot(id)
	if !ok {
		return
	}
	m.form = &botForm{id: id, row: row}
	p := &picker{title: "Edit " + b.Name, sel: row, hint: "Enter changes the row and saves · Esc closes"}
	if id == "" {
		p.title, p.hint = "New bot", "Enter changes the row · Create bot makes it · Esc closes (/bot new comes back)"
	}
	p.items = append(m.profileRows(b), m.pictureRows(id)...)
	if id == "" {
		p.items = append(p.items, pickItem{label: "Create bot", desc: "with what the rows above say", value: "create"})
	} else {
		p.items = append(p.items,
			pickItem{label: "Duplicate", desc: "a copy of the profile and the picture", value: "duplicate"},
			pickItem{label: "Delete bot", desc: "its chats and memory go to the trash", value: "delete"})
	}
	// The form is seen whole where the screen has the rows for it (its
	// last rows are actions); on a short one it scrolls.
	p.rows = min(len(p.items), max(8, m.height-10))
	p.onPick = func(it pickItem) tea.Cmd { return m.botField(b, it.value) }
	m.openPicker(p)
}

// noPictures is why the picture rows of the form do nothing on this
// server ("" when they do): pictures need an image model there.
func (m *Model) noPictures() string {
	if m.info == nil || !m.info.Images.Enabled {
		return textNoPictures
	}
	return ""
}

// profileRows are the settings of a profile, in the order of
// formRows. A new bot shows what the server will fill in where
// nothing is chosen yet.
func (m *Model) profileRows(b bots.Bot) []pickItem {
	onOff := map[bool]string{true: "on: it can search the web and read pages", false: "off"}
	preset := "Custom: a set of tools chosen through the API"
	if p, ok := client.Preset(client.PresetOf(b.DisabledTools)); ok {
		preset = p.Label
	}
	model, accent := "the server's default", "the default colour"
	if b.Model != "" {
		model = m.nameAndHost(b.Model) + " (new chats; open chats keep theirs)"
	}
	if b.Accent != "" {
		accent = accentStyle(b.Accent).Render("■ " + b.Accent)
	}
	noPictures := m.noPictures()
	rows := []pickItem{
		{label: "Name", desc: orDefault(b.Name, "not set"), value: "name"},
		m.roleRow(b),
		{label: "Persona", desc: TitleFrom(b.Persona, 60), value: "persona"},
		{label: "Model", desc: model, value: "model"},
		{label: "Thinking", desc: thinkingLabel(orDefault(b.Thinking, "off")), value: "thinking"},
		{label: "Web access", desc: onOff[b.Web], value: "web"},
		{label: "Pictures", desc: map[bool]string{true: "on: it can make pictures when asked", false: "off"}[b.Images && noPictures == ""], value: "images", disabled: noPictures},
	}
	rows = append(rows, m.browserRows(b)...)
	return append(rows,
		// Without the skills the Browser row and the saved logins bring
		// along: those are not switches of their own.
		pickItem{label: "Skills", desc: orDefault(strings.Join(withoutImplied(b.Skills), ", "), "none"), value: "skills"},
		pickItem{label: "Tools", desc: preset, value: "tools"},
		pickItem{label: "Accent", desc: accent, value: "accent"})
}

// roleExample is the example the role's question shows, the same in
// every client.
const roleExample = "e.g. Nutritionist"

// roleRow is the row of the optional role. Where the server keeps
// none the reason has the row to itself: with the hint it was cut.
func (m *Model) roleRow(b bots.Bot) pickItem {
	row := pickItem{label: "Role", desc: orDefault(client.Printable(b.Role), "none (optional, "+roleExample+")"), value: "role", disabled: m.noRoles()}
	if row.disabled != "" {
		row.desc = ""
	}
	return row
}

// noRoles says why a bot cannot be given a role on this server, ""
// when it can: one before 0.5.0 would drop it without a word.
func (m *Model) noRoles() string {
	if m.info != nil && !m.info.Supports(5) {
		return "the server is older than 0.5.0: it keeps no roles"
	}
	return ""
}

// pictureRows are the two ways to a profile picture: from a prompt
// (where the server makes pictures; before the bot exists that needs
// API level 5) and from a file. For a new bot they say which picture
// it will get.
func (m *Model) pictureRows(id string) []pickItem {
	off := m.noPictures()
	if off == "" && id == "" && m.info != nil && !m.info.Supports(5) {
		off = "the server is older than 0.5.0: create the bot, then /bot"
	}
	generate, file := "a profile picture from a prompt", "PNG, JPEG, GIF or WebP, up to 8 MB"
	if off != "" {
		generate = ""
	}
	if d := m.draft; id == "" && d != nil && d.picture != nil {
		if d.from == fromPrompt {
			generate = strings.TrimPrefix(generate+" · in use", " · ")
		} else {
			file += " · in use: " + d.from
		}
	}
	return []pickItem{
		{label: "Generate picture", desc: generate, value: "avatar", disabled: off},
		{label: "Picture from a file", desc: file, value: "picture"},
	}
}

func orDefault(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

// formRows is the order of the form's rows, to find one by its field.
// The first sixteen are the same for a new bot and for one that exists;
// a new bot's form ends with "Create bot" (createRow) where the other
// has Duplicate and Delete.
var formRows = []string{"name", "role", "persona", "model", "thinking", "web", "images", "browser", "browser_submit", "browser_domains", "vault", "skills", "tools", "accent", "avatar", "picture", "duplicate", "delete"}

// createRow is the row of "Create bot" in the form of a new bot.
const createRow = 16

// patchBot saves fields of a bot and comes back to the form (or to
// what reopen shows: the skills list stays open while boxes are
// ticked). For the bot that is being made ("") the fields change the
// draft and nothing is sent.
func (m *Model) patchBot(id, field string, fields map[string]any, reopen func()) tea.Cmd {
	if reopen == nil {
		reopen = func() { m.openBotForm(id, slices.Index(formRows, field)) }
	}
	if id == "" {
		err := m.draft.apply(fields)
		reopen()
		if err != nil {
			return m.setNotify(err.Error(), noticeTime)
		}
		return nil
	}
	return m.do("save", func() (func() tea.Cmd, error) {
		saved, err := m.be.PatchBot(id, fields)
		return func() tea.Cmd {
			for i := range m.bots {
				if m.bots[i].ID == id {
					m.bots[i].Bot = *saved
				}
			}
			reopen()
			return m.setNotify("Saved. It applies from your next message.", noticeTime)
		}, err
	})
}

// apply changes the draft by the fields a PATCH would carry: the same
// names, so the rows of the form need not know which bot they change.
func (d *botDraft) apply(fields map[string]any) error {
	data, err := json.Marshal(fields)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, &d.bot)
}
