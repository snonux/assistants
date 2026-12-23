package tui

import (
	"maps"
	"slices"
	"strconv"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"git.buetow.org/assistants/internal/client"
)

// The settings of the group chat (Ctrl-S in the room). They are the
// server's, so they hold for all clients. Each change is saved at once.

const (
	groupFormTitle = "Group chat settings"
	textGroupForm  = "↑/↓ choose · ←/→ less or more · Enter switches, or asks for a number · saved at once, for all clients · Esc"
	textGroupOld   = "The server is too old for the group settings."
	groupBotRow    = "bot:" // begins the value of a bot's row
)

var groupLengths = []string{"brief", "normal", "detailed"}

// openGroupForm lists the settings, on the row whose value is sel.
func (m *Model) openGroupForm(sel string) tea.Cmd {
	g := m.group
	if g.room == nil {
		return nil
	}
	if g.room.Settings == nil {
		return m.setNotify(textGroupOld, noticeTime)
	}
	p := &picker{title: groupFormTitle, hint: textGroupForm, items: groupFormRows(g.room), rows: 14}
	p.sel = max(0, slices.IndexFunc(p.items, func(it pickItem) bool { return it.value == sel }))
	p.onPick = func(it pickItem) tea.Cmd { return m.groupPick(g, it.value) }
	p.onKey = func(key string, it pickItem) (tea.Cmd, bool) {
		switch key {
		case "left":
			return m.groupStep(g, it.value, -1), true
		case "right":
			return m.groupStep(g, it.value, 1), true
		case " ":
			return m.groupStep(g, it.value, 0), true
		}
		return nil, false
	}
	m.openPicker(p)
	return nil
}

// refreshGroupForm draws the open list anew after a change.
func (m *Model) refreshGroupForm(g *groupRoom) {
	if m.mode == modePicker && m.pick != nil && m.pick.title == groupFormTitle && g.room.Settings != nil {
		m.pick.items = groupFormRows(g.room)
	}
}

func groupFormRows(room *client.GroupChat) []pickItem {
	s := room.Settings
	onOff := func(on bool) string {
		if on {
			return "on"
		}
		return "off"
	}
	rows := []pickItem{
		{label: "Group chat: " + onOff(s.Enabled), value: "enabled", desc: "off: nobody can write and no bot answers"},
		{label: "Response probability: " + itoa(s.ReplyChance) + " %", value: "reply_chance", desc: "of an answer when no bot is named"},
		{label: "Follow-up probability: " + itoa(s.FollowupChance) + " %", value: "followup_chance", desc: "that another bot joins in after a reply"},
		{label: "Bots per message: at most " + itoa(s.MaxReplies), value: "max_replies"},
		{label: "Reply length: " + client.Printable(s.ReplyLength), value: "reply_length"},
		{label: "Bots may hand over to each other: " + onOff(s.Handoffs), value: "handoffs", desc: "with @name"},
	}
	for _, p := range room.Participants {
		it := pickItem{label: oneLine(client.Printable(p.Name)), value: groupBotRow + p.ID, mark: !slices.Contains(s.Muted, p.ID)}
		if !it.mark {
			it.desc = "muted"
		}
		rows = append(rows, it)
	}
	return rows
}

// groupPick is Enter: a switch flips, a percentage is asked for.
func (m *Model) groupPick(g *groupRoom, row string) tea.Cmd {
	if row != "reply_chance" && row != "followup_chance" {
		return m.groupStep(g, row, 0)
	}
	now := g.room.Settings.ReplyChance
	title := "Response probability in percent"
	if row == "followup_chance" {
		now, title = g.room.Settings.FollowupChance, "Follow-up probability in percent"
	}
	m.openAsk(title, "0 to 100", itoa(now), false, func(text string) tea.Cmd {
		n, err := strconv.Atoi(strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(text), "%")))
		if err != nil || n < 0 || n > 100 {
			return tea.Batch(m.openGroupForm(row), m.setNotify("A probability is a number from 0 to 100.", noticeTime))
		}
		cmd := m.setGroup(g, row, n)
		return tea.Batch(cmd, m.openGroupForm(row))
	})
	return nil
}

// groupStep moves a value down (-1) or up (1), or with 0 to the next one.
func (m *Model) groupStep(g *groupRoom, row string, by int) tea.Cmd {
	s := g.room.Settings
	percent := func(n int) int { return min(100, max(0, n+10*by)) }
	switch row {
	case "enabled":
		return m.setGroup(g, row, !s.Enabled)
	case "handoffs":
		return m.setGroup(g, row, !s.Handoffs)
	case "reply_chance":
		return m.setGroup(g, row, percent(s.ReplyChance))
	case "followup_chance":
		return m.setGroup(g, row, percent(s.FollowupChance))
	case "max_replies":
		if by == 0 {
			return m.setGroup(g, row, s.MaxReplies%8+1)
		}
		return m.setGroup(g, row, min(8, max(1, s.MaxReplies+by)))
	case "reply_length":
		if by == 0 {
			by = 1
		}
		i := slices.Index(groupLengths, s.ReplyLength) + by
		return m.setGroup(g, row, groupLengths[(i+len(groupLengths))%len(groupLengths)])
	}
	id := strings.TrimPrefix(row, groupBotRow)
	muted := slices.DeleteFunc(slices.Clone(s.Muted), func(x string) bool { return x == id })
	if len(muted) == len(s.Muted) {
		muted = append(muted, id)
	}
	return m.setGroup(g, row, muted)
}

// setGroup shows a change at once and saves it.
func (m *Model) setGroup(g *groupRoom, row string, value any) tea.Cmd {
	s := *g.room.Settings
	field := row
	switch v := value.(type) {
	case bool:
		if row == "enabled" {
			s.Enabled = v
		} else {
			s.Handoffs = v
		}
	case int:
		switch row {
		case "reply_chance":
			s.ReplyChance = v
		case "followup_chance":
			s.FollowupChance = v
		default:
			s.MaxReplies = v
		}
	case string:
		s.ReplyLength = v
	case []string:
		s.Muted, field = v, "muted"
	}
	g.room.Settings = &s
	m.refreshGroupForm(g)
	if g.unsaved == nil {
		g.unsaved = map[string]any{}
	}
	g.unsaved[field] = value
	return m.saveGroup(g)
}

// saveGroup sends the changes, one request after another: two at once
// could arrive the wrong way round and leave the older value.
func (m *Model) saveGroup(g *groupRoom) tea.Cmd {
	if g.saving || len(g.unsaved) == 0 {
		return nil
	}
	fields, be := maps.Clone(g.unsaved), m.be
	clear(g.unsaved)
	g.saving = true
	return func() tea.Msg {
		_, err := be.ChangeGroupChat(fields)
		return actionMsg{then: func() tea.Cmd {
			g.saving = false
			var note tea.Cmd
			if err != nil {
				clear(g.unsaved) // the next read shows what the server has
				note = m.setNotify("not saved: "+errText(err), noticeTime)
			}
			if len(g.unsaved) > 0 || m.group != g {
				return tea.Batch(note, m.saveGroup(g))
			}
			return tea.Batch(note, m.readGroup(g))
		}}
	}
}
