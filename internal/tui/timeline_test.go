package tui

import (
	"errors"
	"testing"

	"git.buetow.org/assistants/internal/client"
)

// syncedBackend is a server that tells about its replication.
type syncedBackend struct {
	*fakeBackend
	err error
}

func (b *syncedBackend) SyncStatus() (client.SyncStatus, error) {
	return client.SyncStatus{Origin: "here"}, b.err
}

func (b *syncedBackend) Timeline(string) (client.Timeline, error) { return client.Timeline{}, nil }

func TestF8ShowsSyncAndTimeline(t *testing.T) {
	d := newDriver(t, 100)
	d.open()
	be := &syncedBackend{fakeBackend: d.be}
	d.m.be = be
	d.key("f8")
	if d.m.viewer == nil {
		t.Fatal("F8 opened nothing")
	}
	d.wantView("Recent activity")
	d.key("esc")
	be.err = errors.New("server says no")
	d.key("f8")
	d.wantView("server says no")
}
