package tui

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"git.buetow.org/assistants/internal/client"
)

// shellOutput keeps the beginning of a command's output. The lock is for a
// background process, which can write while the result is taken.
type shellOutput struct {
	mu        sync.Mutex
	buf       strings.Builder
	truncated bool
}

func (o *shellOutput) Write(b []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	n := min(len(b), (64<<10)-o.buf.Len())
	o.buf.Write(b[:n])
	if n < len(b) {
		o.truncated = true
	}
	return len(b), nil
}

func (o *shellOutput) result() client.ShellResult {
	o.mu.Lock()
	defer o.mu.Unlock()
	return client.ShellResult{Output: o.buf.String(), Truncated: o.truncated}
}

// LocalShell belongs exclusively to the user's !! shortcut. The tool
// dispatcher and server stream have no route to this function.
func LocalShell(ctx context.Context, dir, command string) (client.ShellResult, error) {
	cmd := exec.CommandContext(ctx, "sh", "-c", command)
	cmd.Dir, cmd.WaitDelay = dir, time.Second
	cancelShellGroup(cmd)
	r, w, err := os.Pipe()
	if err != nil {
		return client.ShellResult{}, err
	}
	cmd.Stdout, cmd.Stderr = w, w
	err = cmd.Start()
	w.Close()
	if err != nil {
		r.Close()
		return client.ShellResult{}, err
	}
	var out shellOutput
	ended := make(chan struct{})
	go func() {
		// To the end, also when nobody waits for it any more: a process
		// left in the background dies of its next line if we stop reading.
		_, _ = io.Copy(&out, r)
		r.Close()
		close(ended)
	}()
	err = cmd.Wait()
	background := false
	select {
	case <-ended:
	case <-time.After(cmd.WaitDelay):
		background = true // a viewer opened with &, say
	}
	res := out.result()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		res.ExitCode, err = exit.ExitCode(), nil
	} else if background {
		res.Output = strings.TrimRight(res.Output, "\n") + "\n[a background process keeps running]"
	}
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	return res, err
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
	if !local && (m.temp != nil || m.reconnecting || m.direct.on) {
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
	m.shellNote = shellDone{}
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
			res, err = be.UserShell(ctx, bot, chat, id, command)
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
	m.shellNote = shellDone{done.id, m.shell.label + "\n" + done.text}
	m.shell = shellState{}
	m.drawShell()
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

// drawShell writes the lines of the command in flight and of the newest
// one that is over. The server's history does not know them, so they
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
