package tui

import (
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func TestSwitchServerRequiresExplicitConfirmation(t *testing.T) {
	d := newDriver(t, 110)
	d.m.opts.OtherServer = "https://backup.example.org"
	d.open()
	f7 := tea.KeyMsg{Type: tea.KeyF7}
	d.send(f7)
	d.wantView("Switch server?", d.m.opts.OtherServer)
	d.key("enter")
	if d.quitted() || d.m.switchServer {
		t.Fatal("Enter should cancel")
	}
	d.send(f7)
	d.key("y")
	if !d.quitted() || !d.m.switchServer {
		t.Fatal("switch did not leave the old session")
	}
}
