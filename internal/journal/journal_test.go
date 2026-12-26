package journal

import (
	"path/filepath"
	"testing"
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
