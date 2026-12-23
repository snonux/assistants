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
	s.read = newDirectInput(in, io.Discard).read
	if err := s.converse(send); err != nil && !errors.Is(err, io.EOF) {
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
			pasteOn + "a\x1b[31m\rb\x1b" + pasteOff + "x\x7f\r":                    "a[31m\nb", // ESC would hide the end mark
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

func TestDirectLeaving(t *testing.T) {
	for keys, want := range map[string]string{
		"half a ques\x03hello\r":                 "hello",   // Ctrl-C clears the line
		"abcd\x02\x02\x04\r":                     "abd",     // Ctrl-D deletes under the cursor
		"\x03never\r":                            "",        // nothing to lose: leaves at once
		"\x04never\r":                            "",        //
		"/quit\rnever\r":                         "",        //
		"one\r\x03two\r\x03\x03never\r":          "one|two", // the second one in a row leaves
		"one\r\x04two\r\x04\x04never\r":          "one|two", //
		"one\r/quit\rtwo\r/quit\r/exit\rnever\r": "one|two", //
		"one\r\x03x\x03\x03two\r":                "one|two", // clearing a line starts over
		"one\r\x03/unknown\r\x03two\r":           "one|two", // nor is one before a command
	} {
		for _, slow := range []bool{false, true} {
			if got := strings.Join(talk(t, &directSession{}, keys, slow), "|"); got != want {
				t.Errorf("%q (slow %v): sent %q, want %q", keys, slow, got, want)
			}
		}
	}
	// The key arrives in the middle of a full buffer of the line editor.
	for n := 240; n < 260; n++ {
		if got := talk(t, &directSession{}, strings.Repeat("x", n)+"\x03hello\r", false); len(got) != 1 || got[0] != "hello" {
			t.Fatalf("after %d letters: sent %q", n, got)
		}
	}
	// Synced turns are safe on the server.
	s := &directSession{turns: []client.Exchange{{ID: "a"}}, synced: 1}
	if got := talk(t, s, "\x03never\r", false); len(got) != 0 {
		t.Errorf("asked although all is synced: %q", got)
	}
}
