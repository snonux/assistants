package browse

import (
	"testing"
	"time"
)

// One request for every chat: the questions carry the chat they wait
// in, answered ones are gone, and the per-chat list keeps its shape.
func TestConfirmsListAll(t *testing.T) {
	c := NewConfirms()
	now := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	c.now = func() time.Time { return now }
	c.add(&Caller{BotID: "b1", ChatID: "c1"}, &Pending{Kind: KindSubmit, Text: "first"}, time.Minute)
	c.add(&Caller{BotID: "b2", ChatID: "c2"}, &Pending{Kind: KindLogin, Text: "second"}, 2*time.Minute)
	all := c.ListAll()
	if len(all) != 2 || all[0].Text != "first" || all[0].BotID != "b1" || all[0].ChatID != "c1" ||
		all[1].Text != "second" || all[1].BotID != "b2" || all[1].ChatID != "c2" {
		t.Fatalf("all: %+v", all)
	}
	if err := c.Answer("b1", "c1", all[0].ID, true); err != nil {
		t.Fatal(err)
	}
	if all := c.ListAll(); len(all) != 1 || all[0].ChatID != "c2" {
		t.Fatalf("after the answer: %+v", all)
	}
	if per := c.List("b1", "c1"); len(per) != 0 {
		t.Fatalf("the per-chat list: %+v", per)
	}
	// The registry drops a question at its timer, but a list read in
	// the same instant must not show one whose time is already up.
	c.now = func() time.Time { return now.Add(3 * time.Minute) }
	if all := c.ListAll(); len(all) != 0 {
		t.Errorf("expired questions are still listed: %+v", all)
	}
	if per := c.List("b2", "c2"); len(per) != 0 {
		t.Errorf("an expired question is in its chat's list: %+v", per)
	}
}
