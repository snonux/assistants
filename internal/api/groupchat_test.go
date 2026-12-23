package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"git.buetow.org/assistants/internal/bots"
	"git.buetow.org/assistants/internal/client"
	"git.buetow.org/assistants/internal/groupchat"
)

func TestGroupChatAPIRequiresOwnerAndPublishesOnlyRoomData(t *testing.T) {
	e := newEnv(t)
	if _, err := e.server.Bots.Create(bots.Bot{Name: "Ada", Persona: "profile text is private"}); err != nil {
		t.Fatal(err)
	}
	e.server.GroupChat = groupchat.Open(filepath.Join(e.config, "group.json"),
		func(context.Context, string, string) (string, error) { return "Hello, group.", nil }, nil)
	srv := httptest.NewServer(e.server.Handler())
	defer srv.Close()
	e.srv = srv
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		req := httptest.NewRequest(method, "/api/group-chat", nil)
		rec := httptest.NewRecorder()
		srv.Config.Handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("anonymous %s: %d", method, rec.Code)
		}
	}

	var data map[string]any
	if code := e.do("GET", "/api/group-chat", nil, &data); code != 200 {
		t.Fatalf("group view: %d", code)
	}
	participants := data["participants"].([]any)
	if len(participants) != 1 || participants[0].(map[string]any)["name"] != "Ada" {
		t.Fatalf("participants %v", participants)
	}
	for k := range participants[0].(map[string]any) {
		if k != "id" && k != "name" && k != "handle" && k != "muted" {
			t.Fatalf("unexpected participant field %q", k)
		}
	}
	c := client.New(srv.URL, testToken)
	groupSettings(t, e, c)
	if err := c.SendGroupChat("group-turn", "Hello @ada."); err != nil {
		t.Fatal(err)
	}
	room, err := c.GroupChat()
	if err != nil || len(room.Messages) == 0 || room.Messages[0].Text != "Hello @ada." {
		t.Fatalf("transcript %+v, %v", room, err)
	}
	for deadline := time.Now().Add(time.Second); room.Running && time.Now().Before(deadline); {
		time.Sleep(time.Millisecond)
		room, err = c.GroupChat()
		if err != nil {
			t.Fatal(err)
		}
	}
	if room.Running || len(room.Messages) != 2 || room.Messages[1].Text != "Hello, group." {
		t.Fatalf("settled transcript: %+v", room)
	}
}

// groupSettings changes the settings through the API and puts them back.
func groupSettings(t *testing.T, e *env, c *client.Client) {
	t.Helper()
	id := func() string { room, _ := c.GroupChat(); return room.Participants[0].ID }()
	set, err := c.ChangeGroupChat(map[string]any{"enabled": false, "reply_chance": 20, "muted": []string{id}})
	if err != nil || set.Enabled || set.ReplyChance != 20 || set.FollowupChance != 50 {
		t.Fatalf("change: %+v %v", set, err)
	}
	room, err := c.GroupChat()
	if err != nil || room.Settings == nil || room.Settings.ReplyChance != 20 || room.Off != groupchat.SwitchedOff || !room.Participants[0].Muted {
		t.Fatalf("room after the change: %+v %v", room, err)
	}
	if code := e.do("POST", "/api/group-chat", map[string]string{"id": "while-off", "text": "Hello"}, nil); code != http.StatusServiceUnavailable {
		t.Errorf("a message while off: %d", code)
	}
	if code := e.do("PATCH", "/api/group-chat/settings", map[string]any{"reply_chance": 101}, nil); code != http.StatusBadRequest {
		t.Errorf("101 percent: %d", code)
	}
	req := httptest.NewRequest(http.MethodPatch, "/api/group-chat/settings", nil)
	rec := httptest.NewRecorder()
	e.server.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("anonymous change: %d", rec.Code)
	}
	if _, err := c.ChangeGroupChat(map[string]any{"enabled": true, "reply_chance": 100, "muted": []string{}}); err != nil {
		t.Fatal(err)
	}
}
