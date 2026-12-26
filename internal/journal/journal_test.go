package journal

import (
	"path/filepath"
	"testing"
	"time"
)

func TestDurableOrderAndPaging(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "private")
	j, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	origin := j.Origin
	for i := range 5 {
		chat := "one"
		if i == 2 {
			chat = "two"
		}
		j.Record(Event{Chat: chat, Kind: "test"})
	}
	if err = j.Close(); err != nil {
		t.Fatal(err)
	}
	j, err = Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer j.Close()
	rows, err := j.Recent("one", 5, 2)
	if err != nil || len(rows) != 2 || rows[0].Seq != 4 || rows[1].Seq != 2 || origin != j.Origin {
		t.Fatal(rows, err)
	}
	if rows[0].At.IsZero() || rows[0].ID == rows[1].ID || rows[0].Origin != origin || j.Dropped() != 0 {
		t.Fatal(rows)
	}
}

func TestReplicationIsIdempotent(t *testing.T) {
	a, err := Open(filepath.Join(t.TempDir(), "journal"))
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	dir := filepath.Join(t.TempDir(), "journal")
	b, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err = a.append([]Event{{ID: "event", At: time.Now(), Kind: "tool_execution_end"}}); err != nil {
		t.Fatal(err)
	}
	batch, err := a.Outgoing(0)
	if err != nil || len(batch) != 1 {
		t.Fatal(err)
	}
	if err = b.Receive(a.Origin, batch); err != nil {
		t.Fatal(err)
	}
	b.Close()
	b, err = Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	if err = b.Receive(a.Origin, batch); err != nil {
		t.Fatal(err)
	}
	feed, err := b.Recent("", 0, 10)
	if err != nil || len(feed) != 1 || feed[0].ID != "event" || feed[0].Origin != a.Origin || !feed[0].At.Equal(batch[0].At) {
		t.Fatal("missing or duplicate event", err)
	}
	if echo, err := b.Outgoing(0); err != nil || len(echo) != 0 {
		t.Fatal("echo", err)
	}
	if cursor, err := b.Cursor(a.Origin); err != nil || cursor != batch[0].Seq {
		t.Fatal("cursor", err)
	}
}
