package chats

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
)

// startShell runs a command that lasts until the returned function gives
// pi's answer, and returns UserShell's error through the channel.
func startShell(t *testing.T, m *Manager, sp *fakeSpawner, botID string) (*fakePi, func(), chan error) {
	t.Helper()
	c, err := m.Create(botID)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := c.UserShell(context.Background(), "me", "hold")
		done <- err
	}()
	for until := time.Now().Add(5 * time.Second); time.Now().Before(until); time.Sleep(5 * time.Millisecond) {
		sp.mu.Lock()
		procs := append([]*fakePi(nil), sp.procs...)
		sp.mu.Unlock()
		if len(procs) == 0 {
			continue
		}
		pi := procs[len(procs)-1]
		select {
		case id := <-pi.bash:
			return pi, func() {
				pi.emit(fmt.Sprintf(`{"type":"response","id":%q,"command":"bash","success":true,"data":{"output":"done"}}`, id))
			}, done
		default:
		}
	}
	t.Fatal("the command never reached pi")
	return nil, nil, nil
}

func wantShell(t *testing.T, done chan error) {
	t.Helper()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("the command was cut off: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no answer")
	}
}

// A user's command is no run, but its process is in use all the same.
func TestShellSurvivesEviction(t *testing.T) {
	m, sp, bot := setup(t)
	m.MaxProcs = 1
	pi, finish, done := startShell(t, m, sp, bot.ID)
	other, _ := m.Create(bot.ID)
	sub, _ := other.Subscribe(0, "")
	_, _ = other.Prompt(context.Background(), "hi", nil, false)
	next(t, sub, "agent_settled")
	select {
	case <-pi.closed:
		t.Fatal("the process was stopped under the command")
	default:
	}
	finish()
	wantShell(t, done)

	// Once it is over the process is idle like any other.
	third, _ := m.Create(bot.ID)
	_, _ = third.Prompt(context.Background(), "hold", nil, false)
	select {
	case <-pi.closed:
	case <-time.After(5 * time.Second):
		t.Error("the idle process was kept")
	}
}

func TestShellSurvivesProfileEdit(t *testing.T) {
	m, sp, bot := setup(t)
	pi, finish, done := startShell(t, m, sp, bot.ID)
	m.Invalidate(bot.ID)
	select {
	case <-pi.closed:
		t.Fatal("the process was stopped under the command")
	default:
	}
	finish()
	wantShell(t, done)
	select {
	case <-pi.exited: // the edit takes effect now
	case <-time.After(5 * time.Second):
		t.Fatal("the process kept the old profile")
	}
	if n := strings.Count(strings.Join(pi.seen, " "), "bash"); n != 1 {
		t.Errorf("%d commands reached pi", n)
	}
}

// A compaction rewrites the chat for a minute or more. An edit of the
// profile waits for its end, as it does for a run.
func TestCompactionSurvivesProfileEdit(t *testing.T) {
	m, sp, bot := setup(t)
	c, _ := m.Create(bot.ID)
	sub, _ := c.Subscribe(0, "")
	_, _ = c.Prompt(context.Background(), "hi", nil, false)
	next(t, sub, "agent_settled")
	pi := sp.procs[0]
	pi.holdCompact = true // pi is idle: nothing reads it now
	done := make(chan error, 1)
	go func() { done <- c.Compact(context.Background()) }()
	id := <-pi.bash
	m.Invalidate(bot.ID)
	select {
	case <-pi.closed:
		t.Fatal("the process was stopped under the compaction")
	default:
	}
	pi.emit(fmt.Sprintf(`{"type":"response","id":%q,"command":"compact","success":true,"data":{}}`, id))
	wantShell(t, done)
	select {
	case <-pi.closed: // the edit takes effect now
	case <-time.After(5 * time.Second):
		t.Error("the process kept the old profile")
	}
}
