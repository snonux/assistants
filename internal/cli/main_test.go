package cli

import (
	"os"
	"strings"
	"testing"
)

// TestMain drops the ASSISTANTS_ variables of the caller's shell. They win
// over the config file, so with a server exported for the end-to-end checks
// the tests of the file failed, and a test that forgets to set its own
// server would have talked to that one. Tests set what they need with
// t.Setenv.
func TestMain(m *testing.M) {
	for _, pair := range os.Environ() {
		if name, _, _ := strings.Cut(pair, "="); strings.HasPrefix(name, "ASSISTANTS_") {
			_ = os.Unsetenv(name)
		}
	}
	os.Exit(m.Run())
}
