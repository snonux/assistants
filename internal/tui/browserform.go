package tui

import (
	"slices"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/snonux/assistants/internal/bots"
	"github.com/snonux/assistants/internal/client"
)

// The rows of the bot form about the headless browser (API level 6):
// the switch, what it may send without asking, the domains that needs,
// and which saved logins the bot may use. They are rows of the one
// form (botform.go), for a new bot and for one that exists alike. On a
// server without a browser, or one too old for it, they stay in the
// form and say why they do nothing: a server before level 6 would drop
// the fields without a word.

// textBrowserFirst is why the rows under the switch do nothing yet.
const textBrowserFirst = "turn the Browser row on first"

// browserRows are the four rows, in the order of formRows.
func (m *Model) browserRows(b bots.Bot) []pickItem {
	off := m.info.BrowserOff()
	if m.info != nil && !m.info.Supports(6) {
		off = "the server is older than 0.5.0: it has no browser" // short: a row has one line
	}
	needs := off
	if needs == "" && !b.Browser {
		needs = textBrowserFirst
	}
	sends := client.SubmitLabel(b.BrowserSubmit)
	if b.BrowserSubmit == bots.SubmitAllowAll {
		sends += " · " + client.AllowAllWarning
	}
	logins, noLogins := "none", needs
	if n := len(b.Vault); n > 0 {
		logins = itoa(n) + " of the saved logins (/vault)"
	}
	if noLogins == "" {
		noLogins = m.info.VaultOff()
	}
	return []pickItem{
		{label: "Browser", desc: map[bool]string{true: "on: it can open pages, click, fill forms and download files", false: "off"}[b.Browser && off == ""], value: "browser", disabled: off},
		{label: "Browser sends", desc: blankIf(needs, sends), value: "browser_submit", disabled: needs},
		{label: "Allowed domains", desc: blankIf(needs, orDefault(client.Printable(strings.Join(b.BrowserDomains, ", ")), "none")), value: "browser_domains", disabled: needs},
		{label: "Saved logins", desc: blankIf(noLogins, logins), value: "vault", disabled: noLogins},
	}
}

// blankIf leaves a disabled row to its reason: both do not fit.
func blankIf(disabled, desc string) string {
	if disabled != "" {
		return ""
	}
	return desc
}

// browserField is Enter on one of those rows; handled is false for
// every other row.
func (m *Model) browserField(b bots.Bot, field string, save func(map[string]any) tea.Cmd) (cmd tea.Cmd, handled bool) {
	switch field {
	case "browser":
		return save(map[string]any{"browser": !b.Browser}), true
	case "browser_submit":
		m.openPicker(choicePicker("What the browser may send without asking you", orDefault(b.BrowserSubmit, bots.SubmitAsk), submitChoices(),
			func(policy string) tea.Cmd { return save(map[string]any{"browser_submit": policy}) }))
		return nil, true
	case "browser_domains":
		m.openAsk("Allowed domains", "host names like example.org, separated by spaces or commas · used with \"Allow the listed domains\" · empty for none",
			strings.Join(b.BrowserDomains, " "), false, func(text string) tea.Cmd {
				return save(map[string]any{"browser_domains": splitList(text)})
			})
		return nil, true
	case "vault":
		return m.botLogins(b.ID, 0), true
	}
	return nil, false
}

func submitChoices() []pickItem {
	var out []pickItem
	for _, p := range client.SubmitPolicies {
		out = append(out, pickItem{label: p.Label, desc: p.Help, value: p.ID})
	}
	return out
}

// splitList reads words separated by spaces or commas. Never nil: the
// server must get [] to clear a list.
func splitList(text string) []string {
	out := strings.FieldsFunc(text, func(r rune) bool { return r == ',' || r == ' ' || r == '\t' || r == '\n' })
	if out == nil {
		out = []string{}
	}
	return out
}

// botLogins lists the saved logins with a mark on those the bot may
// use; Enter switches one and saves, and the list stays open.
func (m *Model) botLogins(id string, sel int) tea.Cmd {
	return m.do("saved logins", func() (func() tea.Cmd, error) {
		list, err := m.be.Vault()
		return func() tea.Cmd {
			if len(list) == 0 {
				return m.setNotify("There are no saved logins yet: /vault adds one.", noticeTime)
			}
			m.showBotLogins(id, list, sel)
			return nil
		}, err
	})
}

func (m *Model) showBotLogins(id string, list []client.VaultEntry, sel int) {
	b, _ := m.formBot(id)
	p := &picker{title: "Saved logins " + m.formName(id) + " may use", sel: sel, hint: "Enter allows or takes away · the bot never sees a password · Esc back to the bot"}
	for _, e := range list {
		p.items = append(p.items, pickItem{label: client.Printable(e.Label), desc: vaultSites(e), value: e.ID, mark: slices.Contains(b.Vault, e.ID)})
	}
	p.onPick = func(it pickItem) tea.Cmd {
		next := slices.DeleteFunc(slices.Clone(b.Vault), func(s string) bool { return s == it.value })
		if !it.mark {
			next = append(next, it.value)
		}
		if next == nil {
			next = []string{}
		}
		row := m.pick.sel
		return m.patchBot(id, "vault", map[string]any{"vault": next}, func() { m.showBotLogins(id, list, row) })
	}
	p.onEsc = func() tea.Cmd {
		m.openBotForm(id, slices.Index(formRows, "vault"))
		return nil
	}
	m.openPicker(p)
}

// browserCommand is /browser: the browser rows of this bot's form, or
// with on or off the switch itself.
func (m *Model) browserCommand(arg string) tea.Cmd {
	b := m.bot()
	if b == nil {
		return m.setNotify("no bot is open", noticeTime)
	}
	if off := m.info.BrowserOff(); off != "" {
		return m.setNotify(capital(strings.TrimSuffix(off, "."))+".", 2*noticeTime)
	}
	switch strings.ToLower(arg) {
	case "":
		m.openBotForm(b.ID, slices.Index(formRows, "browser"))
		return nil
	case "on", "off":
		id, on := b.ID, strings.ToLower(arg) == "on"
		return m.do("browser", func() (func() tea.Cmd, error) {
			saved, err := m.be.PatchBot(id, map[string]any{"browser": on})
			return func() tea.Cmd {
				for i := range m.bots {
					if m.bots[i].ID == id {
						m.bots[i].Bot = *saved
					}
				}
				return m.setNotify(client.Printable(saved.Name)+"'s browser is "+strings.ToLower(arg)+". It applies from your next message.", noticeTime)
			}, err
		})
	}
	return m.setNotify("usage: /browser [on|off]", noticeTime)
}

// withoutImplied leaves out the skills a bot has through its Browser
// switch and its saved logins: they are not toggles of their own.
func withoutImplied(skills []string) []string {
	return slices.DeleteFunc(slices.Clone(skills), func(s string) bool { return slices.Contains(client.ImpliedSkills, s) })
}
