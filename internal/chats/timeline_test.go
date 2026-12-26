package chats

import (
	"path/filepath"
	"testing"
	"time"

	"git.buetow.org/assistants/internal/journal"
)

func TestObservationPrivacy(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "journal")
	j, err := journal.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	c := &Chat{m: &Manager{Journal: j}, ID: "one"}
	start := c.stamp("agent_start", nil)
	c.stamp("message_update", nil)
	c.stamp("do not store me", nil)
	end := c.stamp("agent_settled", nil)
	c.Temp = true
	c.Observe("private")
	c.stamp("agent_start", nil)
	if start.At.IsZero() || start.ID == end.ID || start.Run == "" || start.Run != end.Run {
		t.Fatal(start, end)
	}
	if err = j.Close(); err != nil {
		t.Fatal(err)
	}
	j, err = journal.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer j.Close()
	rows, err := j.Recent("", 0, 10)
	if err != nil || len(rows) != 3 || rows[0].ID != end.ID || rows[1].Kind != "other" || rows[1].Parent != start.ID {
		t.Fatal(rows, err)
	}
}

func TestActivityMetadata(t *testing.T) {
	var l timeline
	e := journal.Event{Kind: "message_end"}
	l.annotate(&e, []byte(`{"message":{"role":"assistant"}}`), time.Now())
	if e.Kind != "message_end.assistant" {
		t.Fatal(e)
	}
	data := []byte(`{"toolCallId":"call"}`)
	now := time.Now()
	e.Kind = "tool_execution_start"
	l.annotate(&e, data, now)
	e.Kind = "tool_execution_end"
	l.annotate(&e, data, now.Add(time.Second))
	if e.Duration != 1000000 || len(l.tools) != 0 {
		t.Fatal(e)
	}
}
