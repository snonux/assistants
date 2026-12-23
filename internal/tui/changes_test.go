package tui

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"git.buetow.org/assistants/internal/changes"
	"git.buetow.org/assistants/internal/client"
)

type fakeEvents struct {
	next   chan []changes.Change
	opened int
}

func (f *fakeEvents) OpenEvents(context.Context) (Events, error) {
	f.opened++
	return f, nil
}
func (f *fakeEvents) Next(time.Duration) ([]changes.Change, error) {
	list, ok := <-f.next
	if !ok {
		return nil, errors.New("gone")
	}
	return list, nil
}
func (f *fakeEvents) Close() error { return nil }

func TestChangesLoadTheListsAndReconnect(t *testing.T) {
	d := newDriver(t, 100)
	d.open()
	if d.m.followChanges() != nil {
		t.Fatal("asked a server that has no such stream")
	}
	d.be.next = make(chan []changes.Change, 1)
	d.m.info = &client.Info{Events: true}
	connect := d.m.followChanges()
	if connect == nil || d.m.followChanges() != nil {
		t.Fatal("not connected exactly once")
	}
	d.be.next <- []changes.Change{{What: "chats", Bot: "b1"}}
	msg := connect().(eventsMsg)
	d.be.chats["b1"] = append(d.be.chats["b1"], client.ChatInfo{})
	d.be.chats["b1"][len(d.be.chats["b1"])-1].Name = "Made elsewhere"
	batch := d.m.onChanges(msg)().(tea.BatchMsg)
	d.run(batch[1]) // the first one waits for the next change
	d.wantView("Made elsewhere")
	close(d.be.next)
	d.send(batch[0]())
	d.m.info = &client.Info{Events: true} // the lists brought the fake's own
	if d.m.followChanges() == nil {
		t.Error("a lost connection is not opened again")
	}
}

func TestShellOfAnotherWindowIsShownOnce(t *testing.T) {
	d := newDriver(t, 100)
	d.open()
	d.startShell("!date")
	mine := d.m.shell.id
	event := func(seq int, id, command string) {
		d.event(seq, `{"type":"user_shell","client_id":"`+id+`","message":{"role":"bashExecution","command":"`+command+`","output":"out","exitCode":0}}`)
	}
	items := len(d.m.tr.Items)
	event(6, mine, "date")
	d.send(shellDone{mine, "today"})
	event(7, mine, "date") // whichever of the two comes first
	if len(d.m.tr.Items) != items {
		t.Errorf("the own command is shown twice: %d items, had %d", len(d.m.tr.Items), items)
	}
	d.event(8, `{"type":"starting"}`)
	event(9, "other", "uptime")
	d.wantView("Server !uptime", "out")
	d.wantNotView(textWaking)
}

// The history holds the own command too: a reconnect shows it once.
func TestOwnShellResultIsNotDoubledByTheHistory(t *testing.T) {
	d := newDriver(t, 100)
	d.open()
	d.startShell("!date")
	d.send(shellDone{d.m.shell.id, "today"})
	d.run(d.m.connLost(errClosed))
	d.feed(`{"type":"history","running":false,"seq":0,"epoch":"e2","entries":[
		{"id":"1","type":"message","message":{"role":"bashExecution","command":"date","output":"today\n","exitCode":0}}]}`)
	if n := strings.Count(d.view(), "today"); n != 1 {
		t.Errorf("shown %d times:\n%s", n, d.view())
	}
}
