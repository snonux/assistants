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
		if k != "id" && k != "name" && k != "handle" {
			t.Fatalf("unexpected participant field %q", k)
		}
	}
	c := client.New(srv.URL, testToken)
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
