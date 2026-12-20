package cli

import (
	"bytes"
	"io"
	"strings"
	"testing"
	"time"

	"git.buetow.org/assistants/internal/tui"
)

func TestActivityWhileMarkdownBuffers(t *testing.T) {
	var screen bytes.Buffer
	w := newAnswerWriter(&screen, tui.NewRenderer(78, tui.GlamourStyle(true, false)))
	a := &activityLine{out: &screen, width: 79, started: time.Now()}
	w.activity = a
	a.show("Thinking…")
	w.delta("A short answer")
	if a.phase != "Answering…" {
		t.Errorf("buffering phase = %q", a.phase)
	}
	w.finish()
	before, after, ok := strings.Cut(screen.String(), "A short answer")
	if !ok || !strings.Contains(before, "Thinking…") || !strings.Contains(before, "Answering…") || strings.Contains(after, "\r") || a.phase != "" {
		t.Fatalf("screen = %q", screen.String())
	}
	if w.text() != "A short answer" || terminalActivity(&screen, false) != nil {
		t.Fatal("progress must stay out of captured text and pipes")
	}
}

func TestActivityPausesForApproval(t *testing.T) {
	var screen bytes.Buffer
	r := newAskRun(&askOptions{}, nil, io.Discard, &screen)
	r.progress = true
	a := &activityLine{out: &screen, width: 79, started: time.Now()}
	r.out.activity = a
	defer a.clear()
	r.onEvent(nil, tui.Event{Type: "agent_start"})
	r.note("notice")
	if a.phase != "Thinking…" {
		t.Fatalf("phase after notice = %q", a.phase)
	}
	r.onConfirmEvent("browser_confirm", []byte(`{"kind":"mail","id":"test","recipient":"a@example.invalid"}`))
	r.waitFor("Working…")
	if a.phase != "" {
		t.Fatal("redrawing over question")
	}
	if !strings.Contains(screen.String(), "Send this email?") {
		t.Fatalf("screen = %q", screen.String())
	}
}
