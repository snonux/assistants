package tui

import (
	"strings"
	"testing"

	"git.buetow.org/assistants/internal/client"
)

// The rule above the message box says in every chat which of the two
// kinds it is, and /temp and /saved go from one to the other.
func TestTheKindOfChatIsAlwaysSaid(t *testing.T) {
	d := newDriver(t, 130)
	d.open()
	d.wantNotView("● Saved") // a server without temporary chats has one kind only
	d.level4()
	d.wantView("● Saved · /temp: a temporary chat")
	d.command("/saved")
	d.wantView("This chat is saved already")

	d.command("/temp")
	d.wantView("◌ Temporary, not saved · /saved: back to the saved chats")
	d.wantNotView("● Saved")
	d.command("/saved")
	if d.m.chatID != "c1" || d.m.temp != nil {
		t.Fatalf("/saved opened %q", d.m.chatID)
	}
	d.wantView("● Saved", "The temporary chat stays open until its time is up", "◌ Temporary · 58 min") // its row in the sidebar
	d.command("/temp")
	if d.m.chatID != "temp-1" || d.be.temps != 1 {
		t.Errorf("/temp opened %q, %d were made", d.m.chatID, d.be.temps)
	}
}

func TestTheKindOnANarrowScreen(t *testing.T) {
	d := newDriver(t, 40)
	d.open()
	d.level4()
	d.command("/temp")
	d.wantView("─ ◌ Temporary, not saved ─")
	for _, line := range strings.Split(d.view(), "\n") {
		if strings.Contains(line, "/saved: back") {
			t.Errorf("does not fit: %q", line)
		}
	}
}

func TestTreeLines(t *testing.T) {
	var list []client.TreeChat
	for _, depth := range []int{0, 1, 2, 2, 1, 2} {
		list = append(list, client.TreeChat{Depth: depth})
	}
	want := []string{"", "├─ ", "│  ├─ ", "│  └─ ", "└─ ", "   └─ "}
	for i, got := range treeLines(list) {
		if got != want[i] {
			t.Errorf("row %d: %q, want %q", i, got, want[i])
		}
	}
}

func TestBranchesCommand(t *testing.T) {
	d := newDriver(t, 130)
	d.open()
	d.send(infoMsg{info: &client.Info{API: 4}})
	d.command("/branches")
	d.wantView("This server is too old for the tree of branches.")
	d.send(infoMsg{info: &client.Info{API: 4, BranchTree: true}})
	d.be.tree = []client.TreeChat{{ID: "c1", Name: "Espresso talk", Question: "hello there", At: 1}}
	d.command("/tree")
	d.wantView("This chat has no branches")
	d.be.tree = append(d.be.tree,
		client.TreeChat{ID: "gone", Parent: "c1", Depth: 1, Gone: true},
		client.TreeChat{ID: "c2", Parent: "gone", Depth: 2, Name: "Espresso talk (branch)", Question: "and\x1b tea?", At: 2})
	d.command("/branches")
	d.wantView("branches of this chat", "hello there", "you are here · the first chat", "└─ a deleted chat", "   └─ and tea?", "from your message 2")
	d.key("down")
	d.key("enter")
	if d.m.chatID != "c1" {
		t.Errorf("a deleted chat was opened: %q", d.m.chatID)
	}
	d.key("down")
	d.key("enter")
	if d.m.chatID != "c2" {
		t.Errorf("open: %q", d.m.chatID)
	}
}

// A chat that has branches says so too: from there they could not be seen.
func TestAChatSaysThatItHasBranches(t *testing.T) {
	d := newDriver(t, 130)
	d.send(infoMsg{info: &client.Info{API: 4, BranchTree: true}})
	branch := client.ChatInfo{}
	branch.ID, branch.Name, branch.ForkedFrom = "b9", "Espresso talk (branch)", "c1"
	d.be.chats["b1"] = append(d.be.chats["b1"], branch)
	d.open()
	d.wantView("1 branch · /branches shows the tree")
}
