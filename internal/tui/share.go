package tui

import (
	"errors"
	"strconv"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"git.buetow.org/assistants/internal/client"
)

// /share makes a public, read-only link to an answer with its question
// or to the whole chat; /shares lists the links and revokes them
// (docs/API.md, "Shares"). /export downloads a file.

const textShareWarning = "Anyone with this link can read it."

// needShares returns the notice for a server without shares, else nil.
func (m *Model) needShares() tea.Cmd {
	if m.info == nil || !m.info.Shares {
		return m.setNotify(capital(client.ErrSharesOff.Error())+".", 2*noticeTime)
	}
	return nil
}

// shareOptions is a parsed /share line.
type shareOptions struct {
	whole  bool
	days   int
	photos bool
}

func parseShare(arg string) (o shareOptions, err error) {
	words := strings.Fields(arg)
	for i := 0; i < len(words); i++ {
		switch w := words[i]; {
		case w == "chat":
			o.whole = true
		case w == "--photos":
			o.photos = true
		case w == "--days" && i+1 < len(words):
			i++
			if o.days, err = strconv.Atoi(words[i]); err != nil || o.days < 0 {
				return o, errors.New("--days takes a number of days")
			}
		default:
			return o, errors.New("usage: /share [chat] [--days N] [--photos]")
		}
	}
	return o, nil
}

// shareCommand is /share: the last answer with its question, or the
// whole chat.
func (m *Model) shareCommand(arg string) tea.Cmd {
	o, err := parseShare(arg)
	if err != nil {
		return m.setNotify(err.Error(), noticeTime)
	}
	return m.share(lastQuestion(m.tr.Items), o)
}

// share makes the link. q is the user's message whose answer is
// shared (ignored for the whole chat). Entry ids are only in the
// history, so that is loaded first.
func (m *Model) share(q int, o shareOptions) tea.Cmd {
	if m.temp != nil {
		return m.setNotify(textTempNoShare, 2*noticeTime) // the server's 409 sentence
	}
	if m.direct.on {
		// See cannotBranch: another message than the one on screen would
		// be published, and the whole chat would lack these turns.
		return m.setNotify(textDirectOnly, 2*noticeTime)
	}
	if cmd := m.needShares(); cmd != nil {
		return cmd
	}
	switch {
	case m.chatID == "" || (!o.whole && q < 0):
		return m.setNotify("There is nothing to share yet.", noticeTime/2)
	case m.running || m.starting:
		return m.setNotify(textWaitAnswer, noticeTime)
	}
	req := client.ShareRequest{Bot: m.botID, Chat: m.chatID, ExpiresDays: o.days, Photos: o.photos}
	be := m.be
	var ref questionRef
	if !o.whole {
		ref = m.refTo(q)
	}
	return m.do("share", func() (func() tea.Cmd, error) {
		if !o.whole {
			id, entries, err := ref.resolve(be, true)
			if err != nil {
				return nil, err
			}
			if req.Entries = client.AnswerEntries(entries, id); len(req.Entries) == 0 {
				return nil, errors.New("the message is not in the chat's history")
			}
		}
		sh, err := be.CreateShare(req)
		if client.IsBusy(err) {
			return func() tea.Cmd { return m.setNotify(textWaitAnswer, noticeTime) }, nil
		}
		return func() tea.Cmd { return m.onShared(sh) }, err
	})
}

// onShared shows the link in the transcript (the status line would
// lose it after a few seconds) and copies it.
func (m *Model) onShared(sh *client.Share) tea.Cmd {
	link := sh.Link(m.opts.URL)
	if link == "" {
		return m.setNotify("The share was made, but the server gave no usable address for it. /shares lists it.", 2*noticeTime)
	}
	m.tr.Notice("share-"+client.Printable(sh.ID), "Shared: "+link+" · "+textShareWarning)
	m.refreshView(true)
	return tea.Batch(m.copyToClipboard(link), m.setNotify("Link copied. "+textShareWarning, 2*noticeTime))
}

// openShares is /shares: every link, with d to revoke one.
func (m *Model) openShares() tea.Cmd {
	if cmd := m.needShares(); cmd != nil {
		return cmd
	}
	be := m.be
	return m.do("shares", func() (func() tea.Cmd, error) {
		list, err := be.Shares()
		return func() tea.Cmd { m.showShares(list); return nil }, err
	})
}

func (m *Model) showShares(list []client.Share) {
	p := &picker{title: "Shared links", hint: "Enter copies the link · d revokes it · Esc"}
	byID := map[string]client.Share{}
	for _, sh := range list {
		byID[sh.ID] = sh
		label := truncate(first(oneLine(client.Printable(sh.Title)), "(no title)"), maxShareTitle)
		if bot := botLabel(sh.BotName, sh.BotRole); bot != "" {
			// Whose chat it is: the list is of all bots (level 3).
			label = truncate(bot, maxShareBot) + " / " + label
		}
		p.items = append(p.items, pickItem{label: label, desc: shareDesc(sh), value: sh.ID})
	}
	// The link is what tells two shares of one chat apart, and a row
	// has no room for it beside title and dates (it was cut off, on a
	// narrow screen entirely): it is shown whole under the list.
	p.detail = func(it pickItem) string { return sharePtr(byID[it.value]).Link(m.opts.URL) }
	if len(list) == 0 {
		p.hint = "Nothing is shared. /share makes a link. · Esc"
	}
	p.onPick = func(it pickItem) tea.Cmd {
		link := sharePtr(byID[it.value]).Link(m.opts.URL)
		m.closeOverlay()
		return tea.Batch(m.copyToClipboard(link), m.setNotify("Link copied. "+textShareWarning, noticeTime))
	}
	p.onKey = func(key string, it pickItem) (tea.Cmd, bool) {
		if key != "d" || it.value == "" {
			return nil, false
		}
		m.openConfirm("Revoke the link to "+it.label+"?", "The link stops working for everyone who has it.", func() tea.Cmd {
			return m.revokeShare(it.value)
		})
		return nil, true
	}
	m.openPicker(p)
}

func sharePtr(sh client.Share) *client.Share { return &sh }

// maxShareTitle bounds a share's title in the list, so that the dates
// after it stay on the row.
const maxShareTitle = 36

// maxShareBot bounds the bot's name in front of it.
const maxShareBot = 14

// shareDesc is the row's second half: when, how much, until when.
// (The address is the picker's detail line.)
func shareDesc(sh client.Share) string {
	parts := []string{sh.Created.Local().Format("2006-01-02"), itoa(sh.Messages) + " messages"}
	if sh.Photos {
		parts = append(parts, "with photos")
	}
	if sh.Expires != nil {
		parts = append(parts, "until "+sh.Expires.Local().Format("2006-01-02"))
	}
	return strings.Join(parts, " · ")
}

func (m *Model) revokeShare(id string) tea.Cmd {
	be := m.be
	return m.do("revoke", func() (func() tea.Cmd, error) {
		err := be.RevokeShare(id)
		return func() tea.Cmd {
			return tea.Batch(m.openShares(), m.setNotify("The link is revoked.", noticeTime))
		}, err
	})
}

// exportCommand is /export [--html] [--tools] [path]: the chat as a file,
// under the name the server proposes, where downloads go.
func (m *Model) exportCommand(arg string) tea.Cmd {
	if cmd := m.needLevel2(); cmd != nil {
		return cmd
	}
	if m.chatID == "" {
		return m.setNotify("There is nothing to export yet.", noticeTime/2)
	}
	tools, format := false, "md"
	var rest []string
	for _, w := range strings.Fields(arg) {
		switch w {
		case "--tools":
			tools = true
		case "--html":
			format = "html"
		default:
			rest = append(rest, w)
		}
	}
	dest := m.localDir.destination(strings.Join(rest, " "))
	be, bot, chat := m.be, m.botID, m.chatID
	return m.do("export", func() (func() tea.Cmd, error) {
		name, data, err := be.ExportFormat(bot, chat, format, tools)
		if err != nil {
			return nil, err
		}
		file, err := saveNew(dest, name, data)
		return func() tea.Cmd { return m.setNotify("Saved "+file, noticeTime) }, err
	})
}
