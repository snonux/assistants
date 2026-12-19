package tui

import (
	"slices"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/snonux/assistants/internal/client"
)

// /vault: the saved logins (docs/API.md, "Browser and vault"). A list,
// and for each entry a small form of rows like the bot's. A password
// is typed into a masked question, goes to the server in that one
// request and is kept nowhere here: not in a draft, not in the
// history of the message box, not in a notice. The server never sends
// one back, so the form can only replace it.

// vaultMsg is the list, asked for anew whenever it is shown. open,
// when set, is the id of the entry whose form follows (after a save).
type vaultMsg struct {
	list []client.VaultEntry
	open string
	row  int
	err  error
}

// vaultDraft is a saved login that is being made. It holds the typed
// password until "Save" sends it; Esc and the save both drop it.
type vaultDraft struct {
	label, username, notes, password string
	origins                          []string
}

// vaultRows is the order of an entry's rows.
var vaultRows = []string{"label", "origins", "username", "password", "notes"}

// vaultCommand is /vault (and /logins).
func (m *Model) vaultCommand() tea.Cmd {
	if !m.info.Supports(6) {
		return m.setNotify(capital(client.ErrTooOld6.Error())+".", 2*noticeTime)
	}
	if off := m.info.VaultOff(); off != "" {
		return m.setNotify(off, 2*noticeTime)
	}
	return m.loadVault("", 0)
}

func (m *Model) loadVault(open string, row int) tea.Cmd {
	return func() tea.Msg {
		list, err := m.be.Vault()
		return vaultMsg{list: list, open: open, row: row, err: err}
	}
}

func (m *Model) onVault(msg vaultMsg) tea.Cmd {
	switch {
	case client.IsAuth(msg.err):
		return m.authLost()
	case msg.err != nil:
		return m.setNotify("saved logins: "+errText(msg.err), 8*noticeTime/6)
	}
	for _, e := range msg.list {
		if e.ID == msg.open {
			m.showVaultEntry(e, msg.row)
			return nil
		}
	}
	m.showVault(msg.list)
	return nil
}

// vaultSites is the sites of an entry on one line.
func vaultSites(e client.VaultEntry) string {
	return client.Printable(strings.Join(e.Origins, ", "))
}

// showVault lists the saved logins: label, sites, user name and when
// it was last changed. Never a password: the server has none to give.
func (m *Model) showVault(list []client.VaultEntry) {
	p := &picker{title: "Saved logins", filter: true,
		hint:  "Enter edits · Ctrl-D deletes · a bot uses one only after you allowed it in its settings (/browser) · Esc",
		items: []pickItem{{label: "+ New saved login", value: ""}}}
	for _, e := range list {
		desc := vaultSites(e)
		if e.Username != "" {
			desc += " · " + client.Printable(e.Username)
		}
		if !e.Updated.IsZero() {
			desc += " · changed " + e.Updated.Local().Format("2 Jan 2006")
		}
		p.items = append(p.items, pickItem{label: client.Printable(e.Label), desc: desc, value: e.ID})
	}
	byID := func(id string) (client.VaultEntry, bool) {
		i := slices.IndexFunc(list, func(e client.VaultEntry) bool { return e.ID == id })
		if i < 0 {
			return client.VaultEntry{}, false
		}
		return list[i], true
	}
	p.onPick = func(it pickItem) tea.Cmd {
		if e, ok := byID(it.value); ok {
			m.showVaultEntry(e, 0)
			return nil
		}
		m.vaultNew = &vaultDraft{}
		m.showVaultDraft(0)
		return nil
	}
	p.onKey = func(key string, it pickItem) (tea.Cmd, bool) {
		e, ok := byID(it.value)
		if key != "ctrl+d" || !ok {
			return nil, false
		}
		return m.confirmDeleteLogin(e), true
	}
	m.openPicker(p)
}

// confirmDeleteLogin asks before a login is deleted and says which
// bots lose it (the server takes it off their lists).
func (m *Model) confirmDeleteLogin(e client.VaultEntry) tea.Cmd {
	var users []string
	for _, b := range m.bots {
		if slices.Contains(b.Vault, e.ID) {
			users = append(users, client.Printable(b.Name))
		}
	}
	detail := "No bot uses it."
	if len(users) > 0 {
		detail = "These bots lose it: " + strings.Join(users, ", ") + "."
	}
	m.openConfirmStrict("Delete the saved login "+client.Printable(e.Label)+"?", detail, func() tea.Cmd {
		return m.do("delete", func() (func() tea.Cmd, error) {
			err := m.be.DeleteVaultEntry(e.ID)
			return func() tea.Cmd {
				return tea.Batch(m.loadVault("", 0), m.loadBots(false), m.setNotify("Deleted the saved login "+client.Printable(e.Label)+".", noticeTime))
			}, err
		})
	})
	return nil
}

// vaultEntryRows are the rows of an entry, stored or being made.
func vaultEntryRows(label string, origins []string, username, notes, password string) []pickItem {
	return []pickItem{
		{label: "Label", desc: orDefault(client.Printable(label), "not set"), value: "label"},
		{label: "Sites", desc: orDefault(client.Printable(strings.Join(origins, ", ")), "not set · https://example.org"), value: "origins"},
		{label: "User name", desc: orDefault(client.Printable(username), "none"), value: "username"},
		{label: "Password", desc: password, value: "password"},
		{label: "Notes", desc: orDefault(TitleFrom(notes, 60), "none"), value: "notes"},
	}
}

// showVaultEntry is the form of a stored login: Enter on a row changes
// it and saves at once, as in the bot form.
func (m *Model) showVaultEntry(e client.VaultEntry, row int) {
	p := &picker{title: "Saved login " + client.Printable(e.Label), sel: row, hint: "Enter changes the row and saves · Esc back to the list"}
	p.items = append(vaultEntryRows(e.Label, e.Origins, e.Username, e.Notes, "stored · Enter replaces it (it cannot be shown)"),
		pickItem{label: "Delete", desc: "the bots that use it lose it", value: "delete"})
	p.onPick = func(it pickItem) tea.Cmd { return m.vaultField(e, it.value) }
	p.onEsc = func() tea.Cmd { return m.loadVault("", 0) }
	m.openPicker(p)
}

// saveLogin sends one change of a stored login and comes back to its
// form on the row that was changed.
func (m *Model) saveLogin(e client.VaultEntry, field string, change client.VaultChange) tea.Cmd {
	row := slices.Index(vaultRows, field)
	return m.do("save", func() (func() tea.Cmd, error) {
		_, err := m.be.UpdateVaultEntry(e.ID, change)
		if err != nil {
			// The server's sentence (a site that is no origin), with
			// the form open again: nothing typed but a password is lost.
			return func() tea.Cmd { return nil }, vaultRefused{err: err, back: func() { m.showVaultEntry(e, row) }}
		}
		return func() tea.Cmd { return tea.Batch(m.loadVault(e.ID, row), m.setNotify("Saved.", noticeTime)) }, nil
	})
}

// vaultRefused is a save the server refused: the form opens again
// before the sentence is shown.
type vaultRefused struct {
	err  error
	back func()
}

func (v vaultRefused) Error() string { return v.err.Error() }
func (v vaultRefused) Unwrap() error { return v.err }

// vaultField is Enter on a row of a stored login.
func (m *Model) vaultField(e client.VaultEntry, field string) tea.Cmd {
	back := func() { m.showVaultEntry(e, slices.Index(vaultRows, field)) }
	switch field {
	case "label":
		m.openAsk("Label (what the bot asks for, e.g. Gazette)", "", e.Label, false, func(text string) tea.Cmd {
			text = strings.TrimSpace(text)
			return m.saveLogin(e, field, client.VaultChange{Label: &text})
		})
	case "origins":
		m.askSites(e.Origins, back, func(origins []string) tea.Cmd {
			return m.saveLogin(e, field, client.VaultChange{Origins: &origins})
		})
	case "username":
		m.openAsk("User name", "", e.Username, false, func(text string) tea.Cmd {
			return m.saveLogin(e, field, client.VaultChange{Username: &text})
		})
	case "password":
		m.askSecret("New password for "+client.Printable(e.Label), "empty keeps the stored one", func(pw string) tea.Cmd {
			if pw == "" {
				back()
				return m.setNotify("The stored password was kept.", noticeTime)
			}
			return m.saveLogin(e, field, client.VaultChange{Password: &pw})
		})
	case "notes":
		m.openAsk("Notes (for you; the bot does not see them)", "", e.Notes, false, func(text string) tea.Cmd {
			return m.saveLogin(e, field, client.VaultChange{Notes: &text})
		})
	case "delete":
		return m.confirmDeleteLogin(e)
	}
	return nil
}

// askSecret asks for a password with the typing hidden. What is
// typed lives in this one question and in the request that follows.
func (m *Model) askSecret(title, hint string, then func(pw string) tea.Cmd) {
	m.openAsk(title, strings.TrimPrefix(hint+" · not shown, not kept on this machine", " · "), "", true, then)
}

// askSites asks for the sites of a login. An address is cut down to
// its origin by the server; one that is not https is asked about
// first, because the password would travel in the clear.
func (m *Model) askSites(current []string, back func(), then func(origins []string) tea.Cmd) {
	m.openAsk("Sites (one to five)", "addresses like https://example.org, separated by spaces · the login is typed only into exactly these sites · if the site redirects to another host, add that host too",
		strings.Join(current, " "), false, func(text string) tea.Cmd {
			origins := splitList(text)
			plain := slices.IndexFunc(origins, func(o string) bool { return strings.HasPrefix(strings.ToLower(o), "http://") })
			if plain < 0 {
				return then(origins)
			}
			m.openConfirmStrict(client.Printable(origins[plain])+" is not https. Save it anyway?",
				"The password would be sent to that site without encryption.", func() tea.Cmd { return then(origins) })
			return nil
		})
}

// showVaultDraft is the form of a login that is being made. Nothing
// is sent before "Save".
func (m *Model) showVaultDraft(row int) {
	d := m.vaultNew
	if d == nil {
		return
	}
	password := "not set"
	if d.password != "" {
		password = "typed · sent with Save"
	}
	p := &picker{title: "New saved login", sel: row, hint: "Enter changes the row · Save stores it on the server · Esc drops it"}
	p.items = append(vaultEntryRows(d.label, d.origins, d.username, d.notes, password),
		pickItem{label: "Save", desc: "label, sites and password are needed", value: "save"})
	p.onPick = func(it pickItem) tea.Cmd { return m.vaultDraftField(it.value) }
	p.onEsc = func() tea.Cmd {
		m.vaultNew = nil // with the password that was typed
		return m.loadVault("", 0)
	}
	m.openPicker(p)
}

// vaultDraftField is Enter on a row of the login that is being made.
func (m *Model) vaultDraftField(field string) tea.Cmd {
	d := m.vaultNew
	back := func() { m.showVaultDraft(slices.Index(vaultRows, field)) }
	set := func(apply func(text string)) func(string) tea.Cmd {
		return func(text string) tea.Cmd {
			apply(text)
			back()
			return nil
		}
	}
	switch field {
	case "label":
		m.openAsk("Label (what the bot asks for, e.g. Gazette)", "", d.label, false, set(func(t string) { d.label = strings.TrimSpace(t) }))
	case "origins":
		m.askSites(d.origins, back, func(origins []string) tea.Cmd {
			d.origins = origins
			back()
			return nil
		})
	case "username":
		m.openAsk("User name", "", d.username, false, set(func(t string) { d.username = t }))
	case "password":
		m.askSecret("Password", "", set(func(t string) { d.password = t }))
	case "notes":
		m.openAsk("Notes (for you; the bot does not see them)", "", d.notes, false, set(func(t string) { d.notes = t }))
	case "save":
		return m.saveVaultDraft()
	}
	return nil
}

// saveVaultDraft sends the new login. Whatever the answer, the typed
// password leaves this program's memory with the request; after a
// refusal the form is back with everything but it.
func (m *Model) saveVaultDraft() tea.Cmd {
	d := m.vaultNew
	if d.label == "" || len(d.origins) == 0 || d.password == "" {
		return m.setNotify("A saved login needs a label, at least one site and a password.", noticeTime)
	}
	change := client.VaultChange{Label: &d.label, Origins: &d.origins, Username: &d.username, Notes: &d.notes}
	pw := d.password
	change.Password, d.password = &pw, ""
	return m.do("save", func() (func() tea.Cmd, error) {
		made, err := m.be.CreateVaultEntry(change)
		if err != nil {
			return nil, vaultRefused{err: err, back: func() { m.showVaultDraft(slices.Index(vaultRows, "password")) }}
		}
		return func() tea.Cmd {
			m.vaultNew = nil
			return tea.Batch(m.loadVault("", 0), m.setNotify("Saved the login "+client.Printable(made.Label)+". Allow it for a bot in its settings (/browser).", noticeTime))
		}, nil
	})
}
