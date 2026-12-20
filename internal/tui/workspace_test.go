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
