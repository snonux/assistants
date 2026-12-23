package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

// startShell submits a shell shortcut and hands back its command, so
// that a test decides when it runs and when its result arrives.
func (d *driver) startShell(text string) tea.Cmd {
	d.t.Helper()
	d.m.ta.SetValue(text)
	cmd := d.m.submit(false)
	if cmd == nil {
		d.t.Fatal("no command for " + text)
	}
	return cmd
}

// A !! command runs on this machine: the server's connection has no
// say in it, whether the stream resumes or a restarted server sends
// the history again.
func TestLocalCommandSurvivesReconnect(t *testing.T) {
	for name, opening := range map[string]string{
		"resumed": `{"type":"resumed","running":false,"seq":5,"epoch":"e1"}`,
		"history": `{"type":"history","running":false,"seq":0,"epoch":"e2","entries":[]}`,
	} {
		t.Run(name, func(t *testing.T) {
			d := newDriver(t, 100)
			d.open()
			file := filepath.Join(t.TempDir(), "made")
			cmd := d.startShell("!!sleep 0.5; touch " + file + "; echo finished")
			done := make(chan tea.Msg, 1)
			go func() { done <- cmd() }()
			time.Sleep(100 * time.Millisecond)
			d.run(d.m.connLost(errClosed))
			d.feed(opening)
			d.wantView("Running…")
			d.send(<-done)
			if _, err := os.Stat(file); err != nil {
				t.Error("the command was cut off:", err)
			}
			d.wantView("finished")
			d.wantNotView("Running…", "context canceled")
		})
	}
}

// A server command goes with the connection, and its line says so,
// also when the restarted server replaces the transcript.
func TestServerCommandCutOffSaysSo(t *testing.T) {
	d := newDriver(t, 100)
	d.open()
	d.startShell("!sleep 9")
	id := d.m.shell.id
	d.run(d.m.connLost(errClosed))
	d.wantView("Server !sleep 9", "Stopped: the connection")
	d.wantNotView("Running…")
	d.feed(`{"type":"history","running":false,"seq":0,"epoch":"e2","entries":[]}`)
	d.wantView("Server !sleep 9", "Stopped: the connection")
	d.send(shellDone{id, "late"})
	d.wantNotView("late")
}

func TestChatSwitchStopsCommandAndSaysSo(t *testing.T) {
	d := newDriver(t, 100)
	d.open()
	cmd := d.startShell("!!sleep 9")
	done := make(chan tea.Msg, 1)
	go func() { done <- cmd() }()
	d.run(d.m.openChat("b1", "c2"))
	d.feed(`{"type":"history","running":false,"seq":0,"epoch":"e2","entries":[]}`)
	d.wantView("Laptop !!sleep 9", "Stopped: its chat")
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the command outlived its chat")
	}
	d.run(d.m.openChat("b1", "c1"))
	d.wantNotView("sleep 9") // said once, not in every chat from now on
}

// A server command typed into a draft waits for its chat. It has not
// been sent, so it can wait for a second connection as well.
func TestQueuedServerCommandSurvivesReconnect(t *testing.T) {
	d := newDriver(t, 100)
	d.open()
	d.run(d.m.openChat("b1", ""))
	d.run(d.startShell("!ls"))
	d.run(d.m.connLost(errClosed))
	d.m.ta.SetValue("typed meanwhile")
	d.feed(`{"type":"history","running":false,"seq":0,"epoch":"e2","entries":[]}`)
	d.wantView("Server !ls", "typed meanwhile")

	d.run(d.m.openChat("b1", ""))
	d.m.ta.SetValue("")
	d.startShell("!pwd")
	d.run(d.m.openChat("b1", "c1"))
	d.wantView("Server !pwd", "Not run")
}

// The result of a !! command can come while the connection is away. The
// history of the reconnect replaces the transcript and does not know it.
func TestLocalResultDuringOutageStays(t *testing.T) {
	for name, early := range map[string]bool{"before the outage": true, "during the outage": false} {
		t.Run(name, func(t *testing.T) {
			d := newDriver(t, 100)
			d.open()
			cmd := d.startShell("!!echo result-text")
			if early {
				d.send(cmd())
			}
			d.run(d.m.connLost(errClosed))
			if !early {
				d.send(cmd())
			}
			for range 2 { // a second outage does not take it either
				d.feed(`{"type":"history","running":false,"seq":0,"epoch":"e2","entries":[]}`)
				d.wantView("Laptop !!echo result-text", "\n")
				if n := strings.Count(d.view(), "result-text"); n != 2 { // the command and its output
					t.Fatalf("shown %d times:\n%s", n, d.view())
				}
				d.run(d.m.connLost(errClosed))
			}
		})
	}
}

// A command that waits for its chat is not pushed out by a message.
func TestWaitingServerCommandHoldsBotCommands(t *testing.T) {
	d := newDriver(t, 100)
	d.open()
	d.m.shell.waiting = "!ls"
	d.m.ta.SetValue("/remember x")
	d.run(d.m.submit(false))
	if d.m.shell.waiting != "!ls" || d.m.ta.Value() != "/remember x" || len(d.m.outbox) != 0 {
		t.Fatalf("waiting %q, composer %q, outbox %d", d.m.shell.waiting, d.m.ta.Value(), len(d.m.outbox))
	}
}
