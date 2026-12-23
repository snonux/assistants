package cli

import (
	"errors"
	"io"
	"os"
	"strings"
	"testing"
)

// answerOn puts text where a question on the terminal is read.
func answerOn(t *testing.T, text string) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.WriteString(text); err != nil {
		t.Fatal(err)
	}
	w.Close()
	old := os.Stdin
	os.Stdin = r
	t.Cleanup(func() { os.Stdin = old; r.Close() })
}

func TestDirectYes(t *testing.T) {
	directEnv(t)
	t.Setenv("HOME", t.TempDir())
	for answer, want := range map[string]bool{"y\n": true, "YES\n": true, "yes\n": true, "\n": false, "no\n": false, "yesterday\n": false, "": false} {
		s := &directSession{read: func(string) (string, bool, error) { return strings.TrimSuffix(answer, "\n"), false, nil }}
		s.workspace(t.TempDir())
		if (s.files != nil) != want {
			t.Errorf("workspace after %q: on %v", answer, s.files != nil)
		}
		s.files.Close()

		// Saying yes to Direct mode gets as far as the missing key.
		answerOn(t, answer)
		cause := errors.New("offline")
		if err := offerDirectOnFailure("", cause, true); (err != cause) != want {
			t.Errorf("offer after %q: %v", answer, err)
		}
	}
}

// Ctrl-C at the question is a no, and the chat goes on.
func TestDirectWorkspaceQuestionInterrupted(t *testing.T) {
	directEnv(t)
	t.Setenv("HOME", t.TempDir())
	s := &directSession{}
	sent := talk(t, s, "/workspace "+t.TempDir()+"\r\x03hello\r", true)
	if s.files != nil || len(sent) != 1 || sent[0] != "hello" {
		t.Fatalf("sent %q, workspace %v", sent, s.files)
	}
	s = &directSession{read: func(string) (string, bool, error) { return "", false, io.EOF }}
	if s.workspace(t.TempDir()); s.files != nil {
		t.Fatal("on without an answer")
	}
}

// After a no the user reads what holds now.
func TestDirectWorkspaceNoSaysWhatHolds(t *testing.T) {
	directEnv(t)
	t.Setenv("HOME", t.TempDir())
	answer := "no"
	s := &directSession{read: func(string) (string, bool, error) { return answer, false, nil }}
	if out := stdoutOf(t, func() { s.workspace(t.TempDir()) }); !strings.Contains(out, "Not changed. Laptop workspace · off") {
		t.Errorf("after the first no: %q", out)
	}
	first := t.TempDir()
	answer = "yes"
	s.workspace(first)
	defer s.files.Close()
	answer = "no"
	if out := stdoutOf(t, func() { s.workspace(t.TempDir()) }); !strings.Contains(out, "Not changed. Laptop workspace · "+first) {
		t.Errorf("with a workspace open: %q", out)
	}
}

// stdoutOf returns what f prints. The text must fit into a pipe.
func stdoutOf(t *testing.T, f func()) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	old := os.Stdout
	os.Stdout = w
	f()
	os.Stdout = old
	w.Close()
	out, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}
