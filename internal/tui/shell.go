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
	if errors.Is(err, exec.ErrWaitDelay) {
		// The shell exited with 0, and something it started still holds
		// the output open: a viewer opened with &, say. We stop reading
		// after WaitDelay, and the command has succeeded.
		out.Output = strings.TrimRight(out.Output, "\n") + "\n[a background process keeps running]"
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
	server             bool
	cancel             context.CancelFunc
}

// What the line of a command says when something other than its own end
// or Ctrl-C ended it.
const (
	textShellLeft   = "Stopped: its chat was closed."
	textShellCut    = "Stopped: the connection to the server was lost. It may have run there: check before you repeat it."
	textShellNotRun = "Not run: its chat was closed."
)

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
		dir = m.localDir.ShellDir(m.laptop.files)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 95*time.Second)
	id, bot, chat := newClientID(), m.botID, m.chatID
	m.shell = shellState{id: id, server: !local, cancel: cancel, label: label + text}
	m.runStarted = m.now()
	m.drawShell()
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

// stopShell ends the command in flight, or drops the one that waits
// for its chat. The late result is ignored, so its line is closed here.
func (m *Model) stopShell(why string) {
	s := m.shell
	if s.cancel != nil {
		s.cancel()
	}
	m.shell = shellState{}
	if s.waiting != "" {
		s.id, s.label, why = newClientID(), "Server "+s.waiting, textShellNotRun
	}
	if s.id != "" {
		m.shellNote = shellDone{s.id, s.label + "\n" + why}
	}
}

// cutServerShell is for a lost connection. It takes the server's
// command along, whose result may never come. A local command has
// nothing to do with the server, and one that still waits for its chat
// was never sent: both go on.
func (m *Model) cutServerShell() {
	if m.shell.id == "" || !m.shell.server {
		return
	}
	m.stopShell(textShellCut)
	m.drawShell()
	m.refreshView(true)
}

// drawShell writes the lines of the command in flight and of the one
// that was stopped. The server's history does not know them, so they
// are drawn again when it replaces the transcript.
func (m *Model) drawShell() {
	if m.shellNote.id != "" {
		m.tr.Notice(m.shellNote.id, m.shellNote.text)
	}
	if m.shell.id != "" {
		m.tr.Notice(m.shell.id, m.shell.label+"\nRunning…")
	}
}

// sendWaitingShell runs the command that a draft kept until its chat
// was open. What the user typed in the meantime stays in the composer.
func (m *Model) sendWaitingShell() tea.Cmd {
	text := m.shell.waiting
	if text == "" {
		return nil
	}
	m.shell.waiting = ""
	typed := m.ta.Value()
	cmd := m.shellCommand(text)
	m.setComposer(typed)
	m.layout()
	return cmd
}
