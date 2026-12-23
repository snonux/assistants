package tui

import (
	"context"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func TestWorkspaceApprovalAndRevocation(t *testing.T) {
	d := newDriver(t, 100)
	d.open()
	dir := t.TempDir()
	d.m.workspaceCommand(dir)
	d.m.confirmKey(tea.KeyMsg{Type: tea.KeyEnter})
	if d.m.laptop.files != nil {
		t.Fatal("enter approved access")
	}
	for _, end := range []func(){func() { d.m.workspaceCommand("off") }, d.m.closeConn} {
		d.m.workspaceCommand(dir)
		d.m.confirmKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("y")})
		if d.m.laptop.files.Name() != dir {
			t.Fatal("not approved")
		}
		end()
		if d.m.laptop.files != nil {
			t.Fatal("not revoked")
		}
	}
}

func TestUserShellOutput(t *testing.T) {
	d := newDriver(t, 100)
	d.open()
	d.m.ta.SetValue("!!printf 'out'; printf 'err' >&2; exit 7")
	cmd := d.m.submit(false)
	done := cmd().(shellDone)
	d.m.Update(done)
	d.wantView("outerr", "[exit 7]")
	if len(d.m.outbox) != 0 {
		t.Fatal("sent laptop command to the model")
	}
	d.m.ta.SetValue("!ls")
	cmd = d.m.submit(false)
	if !strings.Contains(cmd().(shellDone).text, "Server shell unavailable") {
		t.Fatal("server request executed locally")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := LocalShell(ctx, "", "ls"); err == nil {
		t.Fatal("command after cancellation")
	}
}

func TestBranchOffersWorkspaceWithoutSending(t *testing.T) {
	for _, approve := range []bool{false, true} {
		d := newDriver(t, 240)
		d.open()
		d.level2()
		dir := t.TempDir()
		d.command("/lcd " + dir)
		d.wantView("Bot access off")
		d.command("/workspace .")
		d.key("y")
		d.wantNotView("Bot access off")
		old := d.m.laptop.files
		if old == nil {
			t.Fatal("missing initial grant")
		}
		d.be.fork = branchOf("c9")
		d.run(d.m.branchAt(lastQuestion(d.m.tr.Items), true))
		d.wantView("Enable laptop tools in this branch?")
		if d.m.laptop.files != nil || len(d.m.outbox) != 0 || len(d.be.conn.prompts) != 0 {
			t.Fatal("grant or prompt crossed branches")
		}
		if approve {
			d.key("y")
		} else {
			d.key("n")
		}
		if approve != (d.m.laptop.files != nil) || d.m.laptop.files == old {
			t.Fatal("unexpected branch approval")
		}
		if d.m.ta.Value() != "hello there" || len(d.m.atts) != 1 || len(d.be.conn.prompts) != 0 {
			t.Fatal("lost or sent draft")
		}
		d.m.revokeWorkspace()
	}
}

// enableWorkspace approves a folder in the open chat.
func (d *driver) enableWorkspace(dir string) {
	d.t.Helper()
	d.command("/workspace " + dir)
	d.key("y")
	if d.m.laptop.files == nil {
		d.t.Fatal("workspace not enabled")
	}
	d.t.Cleanup(d.m.revokeWorkspace)
}

const (
	lostNotice = "Laptop access ended"
	askAgain   = "Enable laptop tools again?"
	reopenedOK = `{"type":"resumed","running":false,"seq":5,"epoch":"e1"}`
)

// A lost connection ends the grant. The user hears of it and is asked
// for the same folder again, and only a yes brings it back.
func TestReconnectOffersWorkspaceAgain(t *testing.T) {
	for _, opening := range []string{reopenedOK, `{"type":"history","running":false,"seq":0,"epoch":"e2","entries":[]}`} {
		for _, approve := range []bool{false, true} {
			d := newDriver(t, 240)
			d.open()
			dir := t.TempDir()
			d.enableWorkspace(dir)
			d.run(d.m.connLost(errClosed))
			d.run(d.m.connLost(errClosed)) // the first attempt failed too
			d.wantNotView(askAgain)
			d.send(reconnectMsg{gen: d.m.gen})
			d.feed(opening)
			d.wantView(lostNotice, askAgain, dir)
			if d.m.laptop.files != nil {
				t.Fatal("restored without approval")
			}
			if approve {
				d.key("y")
			} else {
				d.key("n")
			}
			if approve != (d.m.laptop.files != nil) {
				t.Fatal("answer ignored")
			}
			d.wantNotView(askAgain)
			d.feed(reopenedOK)
			d.wantNotView(askAgain) // asked once
		}
	}
}

// The question takes any key for an answer, so it must not open under
// somebody who is typing. It comes with Enter, before the message goes.
func TestWorkspaceOfferWaitsForTyping(t *testing.T) {
	d := newDriver(t, 240)
	d.open()
	d.enableWorkspace(t.TempDir())
	d.typeText("read")
	d.run(d.m.connLost(errClosed))
	d.key("enter")
	if d.m.ta.Value() != "read" || len(d.m.outbox) != 0 {
		t.Fatal("queued a message without its laptop tools")
	}
	d.feed(reopenedOK)
	d.wantView(lostNotice)
	d.wantNotView(askAgain)
	d.key("enter")
	d.wantView(askAgain)
	if d.be.conn.promptCount() != 0 {
		t.Fatal("sent before the answer")
	}
	d.key("n")
	d.key("enter")
	if !waitFor(func() bool { return d.be.conn.promptCount() == 1 }) {
		t.Fatal("not sent after the answer")
	}
}

// A run that went on while the connection was away finishes first: a
// workspace is only chosen in an idle chat.
func TestWorkspaceOfferWaitsForRun(t *testing.T) {
	d := newDriver(t, 240)
	d.open()
	d.enableWorkspace(t.TempDir())
	d.event(6, `{"type":"agent_start"}`)
	d.run(d.m.connLost(errClosed))
	d.feed(`{"type":"resumed","running":true,"seq":6,"epoch":"e1"}`)
	d.wantView(lostNotice)
	d.wantNotView(askAgain)
	d.event(7, `{"type":"agent_settled"}`)
	d.wantView(askAgain)
}

func TestWorkspaceOfferEndsWithItsChat(t *testing.T) {
	d := newDriver(t, 240)
	d.open()
	d.enableWorkspace(t.TempDir())
	d.run(d.m.connLost(errClosed))
	d.run(d.m.openChat("b1", "c2"))
	d.feed(`{"type":"history","running":false,"seq":0,"epoch":"e2","entries":[]}`)
	d.wantNotView(askAgain, lostNotice)
}
