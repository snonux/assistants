package groupchat

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRoomFollowsHandoffsAndKeepsTheTranscript(t *testing.T) {
	list := []Participant{{ID: "a", Name: "Ana"}, {ID: "b", Name: "Béa", Handle: "bea"}, {ID: "c", Name: "Caro", Persona: "Bot profile"}}
	Handles(list)
	path := filepath.Join(t.TempDir(), "room.json")
	r := Open(path, func(_ context.Context, bot, input string) (string, error) {
		switch bot {
		case "b":
			return "I have an idea. @caro what do you think?", nil
		case "c":
			if !strings.Contains(input, "I have an idea.") || !strings.Contains(input, "Bot profile") {
				return "", errors.New("missing shared conversation or persona")
			}
			return "That could work.", nil
		}
		return "", errors.New("unexpected participant")
	}, nil)
	r.pick = func(int) int { return 0 }
	text := "Any ideas @" + list[1].Handle + "?"
	if err := r.Send("owner-turn", text, list); err != nil {
		t.Fatal(err)
	}
	state := waitForRoom(t, r)
	if state.Error != "" || len(state.Messages) != 3 || state.Messages[1].BotID != "b" || state.Messages[2].BotID != "c" {
		t.Fatalf("handoff: %+v", state)
	}
	reopened := Open(path, nil, nil)
	if err := reopened.Send("owner-turn", text, list); err != nil {
		t.Fatal(err)
	}
	if got, err := reopened.State(); err != nil || len(got.Messages) != 3 || got.Running {
		t.Fatalf("reopened: %+v %v", got, err)
	}
	if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != 0600 {
		t.Fatalf("transcript permissions: %v %v", fi, err)
	}
}

func TestRoomOffersAnotherBotATurnAfterPass(t *testing.T) {
	release := make(chan struct{})
	defer close(release)
	list := []Participant{{ID: "a", Name: "Ana"}, {ID: "b", Name: "Bea"}}
	Handles(list)
	r := Open(filepath.Join(t.TempDir(), "room"), func(ctx context.Context, bot, _ string) (string, error) {
		if bot == "b" {
			return "PASS", nil
		}
		select {
		case <-release:
		case <-ctx.Done():
		}
		return "An answer from Ana.", nil
	}, nil)
	r.pick = func(n int) int { return n - 1 }
	if err := r.Send("owner-turn", "Anyone?", list); err != nil {
		t.Fatal(err)
	}
	if err := r.Send("second-turn", "Again?", list); !errors.Is(err, ErrBusy) {
		t.Fatalf("concurrent turn: %v", err)
	}
	if err := r.Send("owner-turn", "Anyone?", list); err != nil {
		t.Fatalf("retry of accepted turn: %v", err)
	}
	release <- struct{}{}
	got := waitForRoom(t, r)
	if got.Error != "" || len(got.Messages) != 2 || got.Messages[1].BotID != "a" {
		t.Fatalf("random turn: %+v", got)
	}
}

func waitForRoom(t *testing.T, r *Room) State {
	t.Helper()
	until := time.Now().Add(2 * time.Second)
	for time.Now().Before(until) {
		got, err := r.State()
		if err != nil {
			t.Fatal(err)
		}
		if !got.Running {
			return got
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("group turn did not finish")
	return State{}
}
