package tui

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"git.buetow.org/assistants/internal/client"
)

// fakeGroup is the server's side of the group chat.
type fakeGroup struct {
	room       client.GroupChat
	groupSent  [][2]string // id, text
	groupErr   error       // SendGroupChat fails with it
	groupPatch []map[string]any
	patchErr   error
}

func (f *fakeGroup) GroupChat() (*client.GroupChat, error) {
	room := f.room
	return &room, nil
}
func (f *fakeGroup) SendGroupChat(id, text string) error {
	f.groupSent = append(f.groupSent, [2]string{id, text})
	return f.groupErr
}
func (f *fakeGroup) ChangeGroupChat(fields map[string]any) (*client.GroupSettings, error) {
	f.groupPatch = append(f.groupPatch, fields)
	if f.patchErr != nil {
		return nil, f.patchErr
	}
	s := *f.room.Settings
	if n, ok := fields["reply_chance"].(int); ok {
		s.ReplyChance = n
	}
	if on, ok := fields["enabled"].(bool); ok {
		if s.Enabled, f.room.Off = on, ""; !on {
			f.room.Off = "The group chat is switched off."
		}
	}
	f.room.Settings = &s
	return &s, nil
}

// openRoom opens /group on a room with two bots and a few messages.
func openRoom(t *testing.T) *driver {
	t.Helper()
	d := newDriver(t, 90)
	d.open()
	at := time.Unix(1000, 0)
	d.be.room = client.GroupChat{
		Participants: []client.GroupParticipant{{ID: "b1", Name: "Ada", Handle: "ada"}, {ID: "b2", Name: "Grace", Handle: "grace"}},
		Settings:     &client.GroupSettings{Enabled: true, ReplyChance: 100, FollowupChance: 50, MaxReplies: 4, Handoffs: true, ReplyLength: "brief"},
		Messages: []client.GroupMessage{
			{ID: "m1", Name: "You", Text: "Hello all", At: at},
			{ID: "m2", BotID: "b1", Name: "Ada", Text: "First point.\x1b[2J", At: at},
			{ID: "m3", BotID: "b1", Name: "Ada", Text: "Second point.", At: at.Add(time.Minute)},
		},
	}
	d.command("/group")
	return d
}

func TestGroupRoomIsCompactAndKeepsTheChatsDraft(t *testing.T) {
	d := openRoom(t)
	d.wantView("Group chat · @ada @grace", "Hello all", "First point.", "Second point.")
	d.wantNotView("\x1b[2J")
	head := "Ada " + time.Unix(1000, 0).Local().Format("15:04")
	if !strings.Contains(d.view(), head) {
		head = "Ada " + time.Unix(1000, 0).Local().Format("2 Jan 15:04")
	}
	if n := strings.Count(d.view(), head); n != 1 {
		t.Errorf("%d heads for two messages in a row:\n%s", n, d.view())
	}
	if rows := strings.Split(d.view(), "\n"); len(rows) != 30 {
		t.Errorf("%d rows on a screen of 30", len(rows))
	}
	d.typeText("later")
	d.key("esc")
	if d.m.group != nil || d.m.ta.Value() != "" {
		t.Fatalf("Esc: room %v, the bot's message box %q", d.m.group != nil, d.m.ta.Value())
	}
	d.command("/group")
	if got := d.m.group.ta.Value(); got != "later" {
		t.Errorf("the unsent text is gone: %q", got)
	}
}

func TestGroupRoomSendsAndRetriesWithTheSameID(t *testing.T) {
	d := openRoom(t)
	d.typeText("Ideas @g")
	d.key("tab")
	if got := d.m.group.ta.Value(); got != "Ideas @grace" {
		t.Fatalf("Tab: %q", got)
	}
	d.be.groupErr = errors.New("connection lost")
	d.key("enter")
	d.wantView("connection lost", "Ideas @grace")
	d.be.groupErr = nil
	d.key("enter")
	if s := d.be.groupSent; len(s) != 2 || s[0] != s[1] || s[0][1] != "Ideas @grace" || len(s[0][0]) < 8 {
		t.Errorf("sent: %v", s)
	}
	if d.m.group.ta.Value() != "" {
		t.Errorf("the text stayed: %q", d.m.group.ta.Value())
	}
	d.be.room.Running = true
	d.run(d.m.readGroup(d.m.group))
	d.wantView(textGroupWaiting)
	d.typeText("too early")
	d.key("enter")
	if len(d.be.groupSent) != 2 {
		t.Error("sent while the bots were answering")
	}
}

func TestGroupReopenRetriesWithTheSameID(t *testing.T) {
	d := openRoom(t)
	d.typeText("ideas?")
	d.be.groupErr = errors.New("connection lost")
	d.key("enter")
	d.key("esc")
	d.command("/group")
	d.be.groupErr = nil
	d.key("enter")
	if s := d.be.groupSent; len(s) != 2 || s[0] != s[1] {
		t.Fatalf("retry changed the message: %v", s)
	}
}

// postAndCloseGroup holds back the reply so the test can reopen the
// room before the model knows whether the post arrived.
func postAndCloseGroup(t *testing.T, d *driver) tea.Msg {
	t.Helper()
	d.typeText("ideas?")
	send := d.m.groupKey(keyMsg("enter"))
	if send == nil {
		t.Fatal("Enter did not send")
	}
	reply := send()
	d.key("esc")
	return reply
}

func TestGroupReopenDuringSend(t *testing.T) {
	d := openRoom(t)
	reply := postAndCloseGroup(t, d)
	d.command("/group")
	d.wantView(textGroupWaiting)
	d.key("enter")
	if s := d.be.groupSent; len(s) != 1 {
		t.Errorf("sent again before the reply: %v", s)
	}
	d.send(reply)
	if got := d.m.group.ta.Value(); got != "" {
		t.Errorf("accepted text stayed in the box: %q", got)
	}
}

func TestGroupReopenKeepsEditsDuringSend(t *testing.T) {
	d := openRoom(t)
	reply := postAndCloseGroup(t, d)
	d.command("/group")
	d.typeText(" anyone?")
	d.send(reply)
	if got := d.m.group.ta.Value(); got != "ideas? anyone?" {
		t.Errorf("edited text after the reply: %q", got)
	}
}

func TestGroupReopenRecognizesDeliveredMessage(t *testing.T) {
	d := openRoom(t)
	d.be.groupErr = errors.New("connection lost")
	reply := postAndCloseGroup(t, d)
	d.be.room.Messages = append(d.be.room.Messages, client.GroupMessage{ID: d.be.groupSent[0][0], Text: "ideas?"})
	d.command("/group")
	d.send(reply)
	d.wantNotView("connection lost")
	if got := d.m.group.ta.Value(); got != "" {
		t.Errorf("delivered text stayed in the box: %q", got)
	}
}

func TestGroupIgnoresAnOlderRead(t *testing.T) {
	d := openRoom(t)
	older := d.m.readGroup(d.m.group)()
	d.be.room.Messages = append(d.be.room.Messages, client.GroupMessage{ID: "m4", Name: "You", Text: "New message"})
	d.run(d.m.readGroup(d.m.group))
	d.wantView("New message")
	d.send(older)
	d.wantView("New message")
}

func TestGroupSettingsWaitForThePreviousSave(t *testing.T) {
	d := openRoom(t)
	d.key("ctrl+s")
	d.key("down")
	left := tea.KeyMsg{Type: tea.KeyLeft}
	_, first := d.m.Update(left)
	if first == nil {
		t.Fatal("no save for the first change")
	}
	reply := first() // The server received the change but hasn't acknowledged it yet.
	d.send(left)
	d.wantView("Response probability: 80 %")
	if len(d.be.groupPatch) != 1 {
		t.Fatalf("saves before the first reply: %v", d.be.groupPatch)
	}
	d.send(reply)
	want := []map[string]any{{"reply_chance": 90}, {"reply_chance": 80}}
	if !reflect.DeepEqual(d.be.groupPatch, want) {
		t.Errorf("saved %v, want %v", d.be.groupPatch, want)
	}
}

func TestGroupSettingsSaveOneFieldAndSwitchOff(t *testing.T) {
	d := openRoom(t)
	d.key("ctrl+s")
	d.wantView("Response probability: 100 %", "Follow-up probability: 50 %", "Bots per message: at most 4", "✓ Ada", "✓ Grace")
	d.key("down")
	d.send(tea.KeyMsg{Type: tea.KeyLeft})
	d.wantView("Response probability: 90 %")
	d.key("enter")
	for range "90" {
		d.key("backspace")
	}
	d.typeText("25")
	d.key("enter")
	d.wantView("Response probability: 25 %")
	d.key("up")
	d.key("enter")
	d.wantView("Group chat: off")
	want := []map[string]any{{"reply_chance": 90}, {"reply_chance": 25}, {"enabled": false}}
	if !reflect.DeepEqual(d.be.groupPatch, want) {
		t.Errorf("saved %v", d.be.groupPatch)
	}
	d.key("esc")
	d.wantView("The group chat is switched off.")
	d.typeText("anyone?")
	d.key("enter")
	if len(d.be.groupSent) != 0 {
		t.Error("sent to a room that is off")
	}
}

func TestGroupSettingsRefusedGoBack(t *testing.T) {
	d := openRoom(t)
	d.be.patchErr = errors.New("disk full")
	d.key("ctrl+s")
	d.key("enter")
	d.wantView("Group chat: on", "not saved: disk full")
}

func TestGroupNeedsAServerThatHasIt(t *testing.T) {
	d := newDriver(t, 100)
	d.open()
	d.level5()
	d.command("/group")
	d.wantView("This server has no group chat.")
	if d.m.group != nil {
		t.Error("the room is open")
	}
	d.m.info.GroupChat = true
	d.command("/group") // one from before the settings
	d.be.room.Settings = nil
	d.key("ctrl+s")
	d.wantView(textGroupOld)
}

func TestGroupHasTheViKeys(t *testing.T) {
	d := newDriver(t, 90)
	d.open()
	d.m.setKeys("vi")
	d.m.resetKeys()
	d.m.localCommand("/group")
	d.typeText("one two")
	d.key("esc")
	if d.m.group == nil {
		t.Fatal("Esc in insert mode closed the room")
	}
	d.typeText("0dw")
	if got := d.m.group.ta.Value(); got != "two" {
		t.Errorf("0dw: %q", got)
	}
	d.key("esc")
	if d.m.group != nil {
		t.Error("Esc in normal mode did not close the room")
	}
}
