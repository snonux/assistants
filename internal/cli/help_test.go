package cli

import (
	"strings"
	"testing"
)

// --help is a question about a command, on every command: it is
// answered and the exit is 0. Only a wrong command line is a usage
// error (2), which a script would count as a failure.
func TestHelpExitsZero(t *testing.T) {
	for _, args := range [][]string{
		{"--help"}, {"-h"}, {"help"},
		{"vault", "--help"}, {"vault", "add", "--help"}, {"vault", "edit", "-h"}, {"vault", "rm", "--help"},
		{"bots", "--help"}, {"bots", "create", "--help"}, {"bots", "edit", "--help"},
		{"confirm", "--help"}, {"ask", "--help"}, {"group", "--help"},
	} {
		if _, _, code := cli(t, "", args...); code != exitOK {
			t.Errorf("assistants %s: exit code %d for a question about the command, want 0", strings.Join(args, " "), code)
		}
	}
}
