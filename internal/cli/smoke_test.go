package cli

import (
	"strings"
	"testing"
)

// The findings of a run against a real server.

// Two bots may have one name; a command that changes or deletes must
// not pick the older one silently.
func TestBotAdminRefusesAnAmbiguousName(t *testing.T) {
	a := newAdminServer(t)
	a.bots = `{"bots":[{"id":"b1","name":"Ada"},{"id":"b2","name":"ada"}]}`
	_, errb, code := cli(t, "", "bots", "delete", "Ada", "--yes")
	if code == 0 || a.called("DELETE") != "" || !strings.Contains(errb, "2 bots are named") || !strings.Contains(errb, "b1, b2") {
		t.Errorf("exit %d, %s, sent %q", code, errb, a.called("DELETE"))
	}
	if _, _, code = cli(t, "", "bots", "delete", "b2", "--yes"); code != 0 || a.called("DELETE /api/bots/b2") == "" {
		t.Errorf("the id works: exit %d", code)
	}
}

// A model not written provider/id is refused before the bot exists:
// the server would create the bot and then reject its settings.
func TestBotsCreateChecksTheModelFirst(t *testing.T) {
	a := newAdminServer(t)
	for _, model := range []string{"nonsense", "/id", "provider/"} {
		_, errb, code := cli(t, "", "bots", "create", "Lin", "--model", model)
		if code != exitUsage || a.called("POST") != "" || !strings.Contains(errb, "provider/id") {
			t.Errorf("%q: exit %d, %s, sent %q", model, code, errb, a.called("POST"))
		}
	}
}

func TestBotsUnknownSubcommandSaysSo(t *testing.T) {
	a := newAdminServer(t)
	_, errb, code := cli(t, "", "bots", "bogus")
	if code != exitUsage || !strings.Contains(errb, "unknown command: bots bogus") || len(a.calls) != 0 {
		t.Errorf("exit %d, %s, calls %v", code, errb, a.calls)
	}
}

// Without a server or a password every command exits like a refused
// login, as docs/terminal.md says (3: not signed in).
func TestNotSignedInExitsWithTheAuthCode(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("ASSISTANTS_URL", "")
	t.Setenv("ASSISTANTS_PASSWORD", "")
	t.Setenv("ASSISTANTS_TOKEN", "")
	t.Setenv("ASSISTANTS_HOME", "")
	for _, args := range [][]string{{"bots", "list"}, {"ask", "hi"}, {"skills", "list"}} {
		if _, errb, code := cli(t, "", args...); code != exitAuth || !strings.Contains(errb, "assistants login") {
			t.Errorf("%v: exit %d, %s", args, code, errb)
		}
	}
}

// `bots create` with a name alone makes a bot that can use the web
// (the help's --web=false says it is on by default): the server takes
// a missing "web" as off.
func TestBotsCreateStartsWithWebOn(t *testing.T) {
	a := newAdminServer(t)
	if _, errb, code := cli(t, "", "bots", "create", "Lin"); code != 0 {
		t.Fatal(errb)
	}
	sent := a.called("POST /api/bots ")
	if !strings.Contains(sent, `"web":true`) || !strings.Contains(sent, `"skills":["bots"]`) {
		t.Errorf("sent %s", sent)
	}
}
