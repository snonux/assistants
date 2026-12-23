package api

import (
	"context"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"git.buetow.org/assistants/internal/bots"
	"git.buetow.org/assistants/internal/changes"
	"git.buetow.org/assistants/internal/client"
	"git.buetow.org/assistants/internal/groupchat"
)

func TestEventsSayWhatToLoadAgain(t *testing.T) {
	e := newEnv(t)
	e.server.GroupChat = groupchat.Open(filepath.Join(e.config, "group.json"),
		func(context.Context, string, string) (string, error) { return "Hello.", nil }, nil)
	e.server.GroupChat.OnChange = e.server.Changes.Group
	srv := httptest.NewServer(e.server.Handler())
	defer srv.Close()
	if _, err := client.New(srv.URL, "wrong").Events(t.Context()); err == nil {
		t.Fatal("open without the password")
	}
	c := client.New(srv.URL, testToken)
	if info, err := c.Info(); err != nil || !info.Events {
		t.Fatalf("info: %v %v", info, err)
	}
	events, err := c.Events(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer events.Close()
	want := func(what string, list ...changes.Change) {
		t.Helper()
		got, err := events.Next(5 * time.Second)
		if err != nil || !slices.Equal(got, list) {
			t.Fatalf("%s: got %v %v", what, got, err)
		}
	}
	want("the opening")
	bot, err := c.CreateBot(bots.Bot{Name: "Ada"})
	if err != nil {
		t.Fatal(err)
	}
	want("a new bot", changes.Change{What: "bots"})
	if _, err := c.CreateChat(bot.ID); err != nil {
		t.Fatal(err)
	}
	want("a new chat", changes.Change{What: "chats", Bot: bot.ID})
	if _, err := c.ChangeGroupChat(map[string]any{"reply_chance": 10}); err != nil {
		t.Fatal(err)
	}
	want("a setting of the room", changes.Change{What: "group"})
	if err := c.DeleteBot("missing"); err == nil {
		t.Fatal("deleted a bot that is not there")
	}
	if list, err := events.Next(2 * changesEvery); err == nil {
		t.Fatalf("a failed request changed %v", list)
	}
}
