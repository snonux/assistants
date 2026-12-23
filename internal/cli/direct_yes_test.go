package cli

import (
	"errors"
	"os"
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
		answerOn(t, answer)
		s := &directSession{}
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
