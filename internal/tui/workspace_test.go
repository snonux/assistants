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
