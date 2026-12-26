package replica

import (
	"context"
	"errors"
	"maps"
	"strings"
	"testing"
)

func fixedChoice(answer string) Review {
	return func(context.Context, string, []byte, []byte, []byte) (string, error) { return answer, nil }
}

func TestAutoExistingDeletion(t *testing.T) {
	a, b := files{"chat/b/c": "history"}, files{}
	s := &Sync{Local: node(t, a), Remote: node(t, b)}
	run(t, s)
	delete(b, "chat/b/c")
	if run(t, s).ConflictCount != 1 {
		t.Fatal("missing manual conflict")
	}
	for _, invalid := range []string{"REMOTE", "edit", "local or remote", ""} {
		s.Auto = fixedChoice(invalid)
		if run(t, s).ConflictCount != 1 || len(b) != 0 || a["chat/b/c"] != "history" {
			t.Fatal("unsafe choice")
		}
	}
	s.Auto = fixedChoice(" LOCAL\n")
	if run(t, s).ConflictCount != 0 || !maps.Equal(a, b) {
		t.Fatal("surviving chat not restored")
	}
	delete(a, "chat/b/c")
	s.Auto = fixedChoice("remote")
	if run(t, s).ConflictCount != 0 || a["chat/b/c"] != "history" {
		t.Fatal("reverse restoration")
	}
}

func TestAutoChatPreservesOtherBranch(t *testing.T) {
	const key = "chat/b/c"
	const header = "{\"type\":\"session\",\"id\":\"c\"}\n"
	a, b := files{key: header + "left\n"}, files{key: header + "right\n"}
	s := &Sync{Local: node(t, a), Remote: node(t, b), Auto: fixedChoice("REMOTE")}
	if run(t, s).ConflictCount != 0 {
		t.Fatal("not resolved")
	}
	run(t, s)
	if !maps.Equal(a, b) || len(a) != 2 || a[key] != header+"right\n" {
		t.Fatal("missing branch")
	}
	for k, v := range a {
		if k != key && !strings.HasSuffix(v, "left\n") {
			t.Fatal("lost alternate history")
		}
	}
}

func TestAutoRejectsStaleAndRetriesOffline(t *testing.T) {
	const key = "memory/b/doc"
	a, b := files{key: "one"}, files{key: "two"}
	s := &Sync{Local: node(t, a), Remote: node(t, b)}
	s.Auto = func(context.Context, string, []byte, []byte, []byte) (string, error) { return "", ErrOffline }
	if run(t, s).ConflictCount != 1 {
		t.Fatal("provider failure must keep warning")
	}
	s.Auto = func(context.Context, string, []byte, []byte, []byte) (string, error) {
		b[key] = "new edit"
		return "local", nil
	}
	if err := s.Run(t.Context()); err != nil || b[key] != "new edit" || a[key] != "one" {
		t.Fatal("stale decision applied", err)
	}
	s.Auto = fixedChoice("remote")
	if run(t, s).ConflictCount != 0 || a[key] != "new edit" {
		t.Fatal("new version not reconsidered")
	}
}

func TestAutoInput(t *testing.T) {
	const prefix = "{\"type\":\"message\",\"message\":{\"role\":\"user\",\"content\":\"shared\"}}\n"
	const message = `{"type":"message","message":{"role":"assistant","content":[{"type":"thinking","thinking":"private"},{"type":"text","text":"visible"}]}}`
	raw := []byte(prefix + message)
	p, err := comparison("chat/b/c", nil, raw, []byte(prefix))
	if err != nil || strings.Contains(string(p), "shared") || strings.Contains(string(p), "private") || !strings.Contains(string(p), "visible") {
		t.Fatal("wrong projection", err)
	}
	p, err = comparison("chat/b/c", nil, raw, nil)
	if err != nil || strings.Contains(string(p), "visible") || !strings.Contains(string(p), `"remote_exists":false`) {
		t.Fatal("unnecessary disclosure")
	}
	if _, err = comparison("upload/b/c", nil, raw, nil); !errors.Is(err, ErrInvalid) {
		t.Fatal("upload routed to model")
	}
}

func TestAutoRetryBudget(t *testing.T) {
	a, b := files{"memory/a": "one"}, files{"memory/a": "two"}
	s := &Sync{Local: node(t, a), Remote: node(t, b)}
	calls := 0
	s.Auto = func(context.Context, string, []byte, []byte, []byte) (string, error) { calls++; return "invalid", nil }
	for range 12 {
		if run(t, s).ConflictCount != 1 {
			t.Fatal("warning cleared")
		}
	}
	if calls != 10 {
		t.Fatal(calls)
	}
}
