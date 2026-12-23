package tui

import (
	"context"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"git.buetow.org/assistants/internal/changes"
)

// The server says when a list or the group room has changed, so what
// another client does shows here at once. The lists are asked for every
// 20 seconds all the same (refreshMsg): for a server without this
// stream, for what changes without a request, and to connect again.

// Events is the stream of changes. *client.Events implements it.
type Events interface {
	// Next returns what to load again; nothing the first time, see client.Events.
	Next(idle time.Duration) ([]changes.Change, error)
	Close() error
}

func (b apiBackend) OpenEvents(ctx context.Context) (Events, error) {
	e, err := b.Client.Events(ctx)
	if err != nil {
		return nil, err
	}
	return e, nil
}

type eventsMsg struct {
	events Events
	list   []changes.Change
	err    error
}

// followChanges connects unless it is connected. It is called with every
// answer of /api/info, which makes that the pace of trying again.
func (m *Model) followChanges() tea.Cmd {
	if m.following || m.info == nil || !m.info.Events || m.direct.on {
		return nil
	}
	m.following = true
	be := m.be
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		events, err := be.OpenEvents(ctx)
		if err != nil {
			return eventsMsg{err: err}
		}
		return nextChange(events)
	}
}

func nextChange(events Events) tea.Msg {
	list, err := events.Next(idleLimit)
	return eventsMsg{events, list, err}
}

func (m *Model) onChanges(msg eventsMsg) tea.Cmd {
	if msg.err != nil {
		if msg.events != nil {
			_ = msg.events.Close()
		}
		m.following = false
		return nil // the chat's own stream says that the server is away
	}
	cmds := []tea.Cmd{func() tea.Msg { return nextChange(msg.events) }}
	lists, group := len(msg.list) == 0, len(msg.list) == 0 // the first answer: load all once
	for _, c := range msg.list {
		if c.What == "group" {
			group = true
		} else {
			lists = true
		}
	}
	if m.direct.on {
		return tea.Batch(cmds...) // the way back loads everything
	}
	if lists {
		cmds = append(cmds, m.refreshLists())
	}
	if group && m.group != nil {
		cmds = append(cmds, m.readGroup(m.group))
	}
	return tea.Batch(cmds...)
}
