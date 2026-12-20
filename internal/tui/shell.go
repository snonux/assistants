package tui

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"git.buetow.org/assistants/internal/client"
)

type shellOutput struct {
	client.ShellResult
	buf strings.Builder
}

func (o *shellOutput) Write(b []byte) (int, error) {
	n := min(len(b), (64<<10)-o.buf.Len())
	o.buf.Write(b[:n])
	if n < len(b) {
		o.Truncated = true
	}
	return len(b), nil
}

// LocalShell belongs exclusively to the user's !! shortcut. The tool
// dispatcher and server stream have no route to this function.
func LocalShell(ctx context.Context, dir, command string) (client.ShellResult, error) {
	var out shellOutput
	cmd := exec.CommandContext(ctx, "sh", "-c", command)
	cmd.Dir, cmd.Stdout, cmd.Stderr = dir, &out, &out
	cmd.WaitDelay = time.Second
	cancelShellGroup(cmd)
	err := cmd.Run()
	out.Output = out.buf.String()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		out.ExitCode = exit.ExitCode()
		err = nil
	}
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	return out.ShellResult, err
}

func ShellText(result client.ShellResult, err error) string {
	text := strings.TrimRight(client.Printable(result.Output), "\n")
	if result.Truncated {
		text += "\n[truncated]"
	}
	switch {
	case err != nil:
		text += "\n" + client.Printable(err.Error())
	case result.Cancelled:
		text += "\nCancelled"
	case result.ExitCode != 0 || text == "":
		text += fmt.Sprintf("\n[exit %d]", result.ExitCode)
	}
	return strings.TrimPrefix(text, "\n")
}

type shellDone struct {
	id   string
	text string
}
type shellState struct {
	id, label, waiting string
	cancel             context.CancelFunc
}

func (m *Model) shellCommand(text string) tea.Cmd {
	local := strings.HasPrefix(text, "!!")
	command := strings.TrimSpace(text[1:])
	if local {
		command = strings.TrimSpace(text[2:])
	}
	if command == "" || strings.ContainsAny(command, "\n\r") {
		return m.setNotify("Enter one shell command", noticeTime)
	}
	if m.running || m.starting || m.shell.id != "" || m.shell.waiting != "" || len(m.outbox) > 0 {
		return m.setNotify("Wait for this chat to become idle", noticeTime)
	}
	if !local && (m.temp != nil || m.reconnecting) {
		return m.setNotify("Server commands need a connected regular chat", noticeTime)
	}
	m.ta.Reset()
	m.resetKeys()
	m.popup = nil
	m.layout()
	if !local && m.chatID == "" {
		m.shell.waiting = text
		return m.createChatFor("")
	}
	return m.runShell(text, command, local)
}

func (m *Model) runShell(text, command string, local bool) tea.Cmd {
	label, dir := "Server ", ""
	if local {
		label = "Laptop "
		if m.laptop.files != nil {
			dir = m.laptop.files.Name()
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 95*time.Second)
	id, bot, chat := newClientID(), m.botID, m.chatID
	m.shell = shellState{id: id, cancel: cancel, label: label + text}
	m.runStarted = m.now()
	m.tr.Notice(id, m.shell.label+"\nRunning…")
	m.refreshView(true)
	return func() tea.Msg {
		defer cancel()
		var res client.ShellResult
		var err error
		if local {
			res, err = LocalShell(ctx, dir, command)
		} else if be, ok := m.be.(apiBackend); ok {
			res, err = be.UserShell(ctx, bot, chat, command)
		} else {
			err = errors.New("Server shell unavailable")
		}
		return shellDone{id, ShellText(res, err)}
	}
}

func (m *Model) finishShell(done shellDone) {
	if done.id != m.shell.id {
		return
	}
	m.tr.Notice(done.id, m.shell.label+"\n"+done.text)
	m.shell = shellState{}
	if !m.running {
		m.starting = false
		m.phase = ""
	}
	m.refreshView(true)
}

func (m *Model) stopShell() {
	if m.shell.cancel != nil {
		m.shell.cancel()
	}
	m.shell = shellState{}
}
