package cli

import (
	"errors"
	"io"
	"strings"
	"testing"
	"testing/iotest"

	"git.buetow.org/assistants/internal/client"
)

// talk types keys into a Direct chat and returns the prompts it sent.
// One byte per read splits every escape sequence, as a slow link may.
func talk(t *testing.T, s *directSession, keys string, slow bool) []string {
	t.Helper()
	var in io.Reader = strings.NewReader(keys)
	if slow {
		in = iotest.OneByteReader(in)
	}
	var sent []string
	send := func(prompt string) {
		sent = append(sent, prompt)
		s.turns = append(s.turns, client.Exchange{Prompt: prompt})
	}
	if err := s.converse(newDirectInput(in, io.Discard).read, send); err != nil && !errors.Is(err, io.EOF) {
		t.Fatal(err)
	}
	return sent
}

const pasteOn, pasteOff = "\x1b[200~", "\x1b[201~"

func TestDirectPaste(t *testing.T) {
	for _, slow := range []bool{false, true} {
		for keys, want := range map[string]string{
			pasteOn + "line one\rline two\r\nline three" + pasteOff + "\r":         "line one\nline two\nline three",
			pasteOn + "a\nb" + pasteOff + "\r":                                     "a\nb",
			"look: " + pasteOn + "a\rb" + pasteOff + " ok?\r":                      "look: a\nb ok?",
			pasteOn + "one line\r" + pasteOff + "\r":                               "one line",
			pasteOn + "/quit\rno command" + pasteOff + "\r":                        "/quit\nno command",
			pasteOn + "a\r" + pasteOff + "b " + pasteOn + "c\rd" + pasteOff + "\r": "a\nb c\nd",
		} {
			if got := talk(t, &directSession{}, keys, slow); len(got) != 1 || got[0] != want {
				t.Errorf("%q (slow %v): sent %q, want one message %q", keys, slow, got, want)
			}
		}
		// Not confirmed with Enter, or a shell command: nothing is sent.
		for _, keys := range []string{pasteOn + "a\rb\r" + pasteOff, pasteOn + "!touch x\r" + pasteOff + "\r"} {
			if got := talk(t, &directSession{}, keys, slow); len(got) != 0 {
				t.Errorf("%q: sent %q", keys, got)
			}
		}
	}
}
