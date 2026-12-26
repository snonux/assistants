package tui

import (
	"git.buetow.org/assistants/internal/client"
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

func TestConflictWarningStaysAcrossRefreshes(t *testing.T) {
	d := newDriver(t, 110)
	d.open()
	d.m.info = &client.Info{SyncConflicts: 2}
	d.m.layout()
	d.wantView("SYNC PAUSED", "F8")
	d.m.onInfo(infoMsg{})
	d.wantView("SYNC PAUSED")
	d.m.info.SyncConflicts = 0
	if len(d.m.bannerLines()) != 0 {
		t.Fatal("warning still active")
	}
}
