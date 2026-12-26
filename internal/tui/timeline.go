package tui

import (
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"git.buetow.org/assistants/internal/client"
)

type timelineMsg struct {
	body string
	err  error
}

func (m *Model) timeline() tea.Cmd {
	be, ok := m.be.(interface {
		SyncStatus() (client.SyncStatus, error)
		Timeline(string) (client.Timeline, error)
	})
	if !ok {
		return m.setNotify("Connect to a server to see its timeline", noticeTime)
	}
	return func() tea.Msg {
		st, err := be.SyncStatus()
		if err != nil {
			return timelineMsg{err: err}
		}
		body := st.String()
		if st.Origin != "" {
			entries, err := be.Timeline("")
			if err != nil {
				return timelineMsg{err: err}
			}
			body += "\nRecent activity\n" + entries.String()
		}
		return timelineMsg{body: "    " + strings.ReplaceAll(body, "\n", "\n    ")}
	}
}
