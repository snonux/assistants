package tui

import (
	"context"
	"path/filepath"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"git.buetow.org/assistants/internal/client"
	"git.buetow.org/assistants/internal/workspace"
)

type laptopState struct {
	files     *workspace.Workspace
	supported bool
	prompt    string
	calls     map[string]bool
	ctx       context.Context
	cancel    context.CancelFunc
}

func (m *Model) resetLaptopRun() {
	l := &m.laptop
	if l.cancel != nil {
		l.cancel()
	}
	l.prompt, l.calls, l.cancel = "", nil, nil
}

func (m *Model) revokeWorkspace() {
	m.resetLaptopRun()
	m.laptop.files.Close()
	m.laptop.files = nil
}

func (m *Model) workspaceCommand(arg string) tea.Cmd {
	switch arg {
	case "", "status":
		if m.laptop.files == nil {
			return m.setNotify("Laptop workspace off · /workspace . to enable the current directory", noticeTime)
		}
		return m.setNotify("Laptop workspace · "+m.laptop.files.Name(), noticeTime)
	case "off":
		m.revokeWorkspace()
		if c, ok := m.conn.(*client.Stream); ok {
			go c.LaptopOff()
		}
		return m.setNotify("Laptop workspace off", noticeTime)
	}
	if m.temp != nil || m.reconnecting || m.running || m.shell.id != "" || len(m.outbox) > 0 {
		return m.setNotify("Choose a workspace in an idle, regular chat", noticeTime)
	}
	return m.confirmWorkspace(m.localDir.Path(arg), "Enable laptop tools?")
}

func (m *Model) confirmWorkspace(path, question string) tea.Cmd {
	dir, err := workspace.Resolve(path)
	if err != nil {
		return m.setNotify(err.Error(), noticeTime)
	}
	gen := m.gen
	m.openConfirmStrict(question, client.Printable(dir)+"\n"+workspace.Warning, func() tea.Cmd {
		if gen != m.gen || m.reconnecting || m.temp != nil || m.running {
			return m.setNotify("Laptop access was not enabled. Use /workspace when the chat is idle.", noticeTime)
		}
		files, err := workspace.Open(dir)
		if err != nil {
			return m.setNotify(err.Error(), noticeTime)
		}
		m.revokeWorkspace()
		m.laptop.files = files
		// Replace the /lcd hint even when it wrapped into the transcript.
		m.tr.RemoveNotice(longNoticeKey)
		m.refreshView(false)
		return m.setNotify("Laptop workspace enabled", noticeTime)
	})
	return nil
}

func (m *Model) workspaceLead() string {
	if m.laptop.files == nil {
		return ""
	}
	return "Laptop " + truncate(client.Printable(filepath.Base(m.laptop.files.Name())), max(4, min(20, m.mainWidth()/5))) + " · "
}

func (m *Model) sendLaptop(stream *client.Stream, id string, out outgoing) tea.Cmd {
	if !m.laptop.supported || m.laptop.files == nil || out.files != m.laptop.files {
		return m.onNoticeError(&client.Record{ClientID: id, Message: "Laptop access unavailable. Check the server version and /workspace status."})
	}
	m.resetLaptopRun()
	m.laptop.prompt = id
	m.laptop.calls = map[string]bool{}
	m.laptop.ctx, m.laptop.cancel = context.WithCancel(context.Background())
	return func() tea.Msg { return sentMsg{err: stream.LaptopPrompt(id, out.text, out.atts)} }
}

func (m *Model) laptopCall(r *client.Record) tea.Cmd {
	c, ok := m.conn.(*client.Stream)
	if !ok {
		return nil
	}
	l := &m.laptop
	if l.files == nil || l.calls == nil || r.ClientID != l.prompt || r.CallID == "" || l.calls[r.CallID] || len(l.calls) >= 32 {
		return func() tea.Msg { return sentMsg{err: c.LaptopResult(r.CallID, "Laptop request refused")} }
	}
	l.calls[r.CallID] = true
	files, parent := l.files, l.ctx
	m.phase = ToolLabel(r.Tool, r.Args)
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(parent, 20*time.Second)
		defer cancel()
		text := files.Call(ctx, r.Tool, r.Args)
		if parent.Err() != nil {
			return nil
		}
		return sentMsg{err: c.LaptopResult(r.CallID, text)}
	}
}
