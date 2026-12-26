package tui

import (
	"encoding/json"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"git.buetow.org/assistants/internal/client"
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
	refresh := func(body string) {
		var info client.Info
		if err := json.Unmarshal([]byte(body), &info); err != nil {
			t.Fatal(err)
		}
		d.m.onInfo(infoMsg{info: &info})
	}
	refresh(`{"sync_conflicts":2}`)
	d.m.layout()
	d.wantView("SYNC PAUSED", "F8")
	d.m.onInfo(infoMsg{})
	d.wantView("SYNC PAUSED")
	refresh(`{"timezone":"UTC"}`)
	d.wantView("SYNC PAUSED")
	if d.m.info.Timezone != "UTC" {
		t.Fatal("discarded the rest of the info response")
	}
	refresh(`{"sync_conflicts":0}`)
	if len(d.m.bannerLines()) != 0 {
		t.Fatal("warning still active")
	}
}
