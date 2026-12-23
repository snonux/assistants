package groupchat

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func ptr[T any](v T) *T { return &v }

// answering opens a room whose bots all answer text; asked counts them.
func answering(t *testing.T, text string) (r *Room, asked func() []string) {
	t.Helper()
	var mu sync.Mutex
	var ids []string
	r = Open(filepath.Join(t.TempDir(), "room.json"), func(_ context.Context, bot, _ string) (string, error) {
		mu.Lock()
		defer mu.Unlock()
		ids = append(ids, bot)
		return text, nil
	}, nil)
	return r, func() []string { mu.Lock(); defer mu.Unlock(); return append([]string{}, ids...) }
}

func trio() []Participant {
	list := []Participant{{ID: "a", Name: "Ana"}, {ID: "b", Name: "Bea"}, {ID: "c", Name: "Caro"}}
	Handles(list)
	return list
}

func TestSettingsDefaultsPartialChangesAndLimits(t *testing.T) {
	r, _ := answering(t, "x")
	if s, err := r.Settings(); err != nil || !s.Enabled || s.ReplyChance != 100 || s.FollowupChance != 50 || s.MaxReplies != 4 || !s.Handoffs || s.ReplyLength != LengthBrief {
		t.Fatalf("defaults: %+v %v", s, err)
	}
	if _, err := r.Change(Change{ReplyChance: ptr(30)}); err != nil {
		t.Fatal(err)
	}
	if s, err := r.Change(Change{Muted: ptr([]string{"b"})}); err != nil || s.ReplyChance != 30 || len(s.Muted) != 1 {
		t.Fatalf("a change undid another: %+v %v", s, err)
	}
	for _, bad := range []Change{{ReplyChance: ptr(101)}, {FollowupChance: ptr(-1)}, {MaxReplies: ptr(0)}, {MaxReplies: ptr(9)}, {ReplyLength: ptr("epic")}} {
		if _, err := r.Change(bad); !errors.Is(err, ErrSettings) {
			t.Errorf("%+v: %v", bad, err)
		}
	}
	if s, _ := r.Settings(); s.ReplyChance != 30 || s.MaxReplies != 4 {
		t.Errorf("a refused change was kept: %+v", s)
	}
}

func TestProbabilitiesDecideWhoSpeaks(t *testing.T) {
	for _, c := range []struct {
		name            string
		reply, followup int
		max             int
		text            string
		want            int
	}{
		{"nobody named, never", 0, 100, 4, "Hello", 0},
		{"named, never otherwise", 0, 0, 4, "Hello @bea", 1},
		{"always, no follow-up", 100, 0, 4, "Hello", 1},
		{"always, everybody", 100, 100, 4, "Hello", 3},
		{"always, at most two", 100, 100, 2, "Hello", 2},
	} {
		t.Run(c.name, func(t *testing.T) {
			r, asked := answering(t, "Yes.") // the real random source: 0 and 100 leave nothing to chance
			if _, err := r.Change(Change{ReplyChance: &c.reply, FollowupChance: &c.followup, MaxReplies: &c.max}); err != nil {
				t.Fatal(err)
			}
			if err := r.Send("owner-turn", c.text, trio()); err != nil {
				t.Fatal(err)
			}
			if got := waitForRoom(t, r); len(asked()) != c.want || got.Error != "" {
				t.Errorf("asked %v, error %q", asked(), got.Error)
			}
		})
	}
}

func TestMutedBotsAndHandoffsOff(t *testing.T) {
	r, asked := answering(t, "What do you say, @caro?")
	if _, err := r.Change(Change{Muted: ptr([]string{"b"}), Handoffs: ptr(false), FollowupChance: ptr(0)}); err != nil {
		t.Fatal(err)
	}
	if err := r.Send("owner-turn", "@ana?", trio()); err != nil {
		t.Fatal(err)
	}
	waitForRoom(t, r)
	if got := strings.Join(asked(), ""); got != "a" {
		t.Errorf("handoff with handoffs off: %s", got)
	}
	if _, err := r.Change(Change{Muted: ptr([]string{"a", "b", "c"})}); err != nil {
		t.Fatal(err)
	}
	if err := r.Send("second-turn", "Anyone?", trio()); !errors.Is(err, ErrMuted) {
		t.Errorf("all muted: %v", err)
	}
}

func TestSwitchingOffStopsTheTurnAndRefusesMessages(t *testing.T) {
	started := make(chan struct{})
	r := Open(filepath.Join(t.TempDir(), "room.json"), func(ctx context.Context, _, _ string) (string, error) {
		close(started) // a second call would panic: no bot is asked after the switch
		<-ctx.Done()
		return "", ctx.Err()
	}, nil)
	if err := r.Send("owner-turn", "Hello", trio()); err != nil {
		t.Fatal(err)
	}
	<-started
	if _, err := r.Change(Change{Enabled: ptr(false)}); err != nil {
		t.Fatal(err)
	}
	if got := waitForRoom(t, r); got.Error != "" || len(got.Messages) != 1 {
		t.Errorf("stopped turn: %+v", got)
	}
	if err := r.Send("second-turn", "Hello?", trio()); !errors.Is(err, ErrOff) || r.Off() != SwitchedOff {
		t.Errorf("send while off: %v, %q", err, r.Off())
	}
	if _, err := r.Change(Change{Enabled: ptr(true)}); err != nil || r.Off() != "" {
		t.Errorf("on again: %v %q", err, r.Off())
	}
}

func TestPromptFollowsTheSettings(t *testing.T) {
	set, list := DefaultSettings(), trio()
	if p := prompt(list[0], list[1:], nil, set); !strings.Contains(p, "Reply briefly if") || !strings.Contains(p, "@handle") || !strings.Contains(p, `"bea"`) {
		t.Errorf("default prompt: %s", p)
	}
	set.Handoffs, set.ReplyLength = false, LengthDetailed
	if p := prompt(list[0], list[1:], nil, set); !strings.Contains(p, "in as much detail") || strings.Contains(p, "@handle") || strings.Contains(p, "handoff") {
		t.Errorf("no handoffs, detailed: %s", p)
	}
}
