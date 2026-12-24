package tui

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"

	"git.buetow.org/assistants/internal/client"
)

// The cases the web UI and the Android app are held to as well.
func TestHelpSearchSharedCases(t *testing.T) {
	data, err := os.ReadFile("../../testdata/help_search.json")
	if err != nil {
		t.Fatal(err)
	}
	var file struct {
		Topics []struct{ ID, Strong, Weak string }
		Cases  []struct {
			Why, Query string
			Want       []string
		}
	}
	if err := json.Unmarshal(data, &file); err != nil {
		t.Fatal(err)
	}
	var items []pickItem
	for _, x := range file.Topics {
		items = append(items, pickItem{label: x.Strong, desc: x.Weak, value: x.ID})
	}
	for _, c := range file.Cases {
		got := []string{}
		for _, it := range searchHelp(items, c.Query) {
			got = append(got, it.value)
		}
		if !slices.Equal(got, c.Want) {
			t.Errorf("%s: %q found %v, want %v", c.Why, c.Query, got, c.Want)
		}
	}
}

func TestTheHelpPageIsTakenApartIntoTopics(t *testing.T) {
	topics := map[string]string{}
	for _, it := range keyTopics() {
		if strings.TrimSpace(it.label) == "" || it.value != "" {
			t.Errorf("not a topic: %+v", it)
		}
		topics[it.label] = it.desc
	}
	for _, want := range []string{"Ctrl-N new chat", "Ctrl-K switch bot or chat (there: Ctrl-R rename, Ctrl-D delete)", "/undo or Ctrl-Z", "Ctrl-C twice quits"} {
		if _, ok := topics[want]; !ok {
			t.Errorf("no topic %q", want)
		}
	}
	if !strings.HasPrefix(topics["Alt-E or /edit"], "edit a message you sent") {
		t.Errorf("Alt-E: %q", topics["Alt-E or /edit"])
	}
	if !strings.Contains(topics["/keys vi|helix|standard"], "in normal mode Enter sends") {
		t.Error("the lines indented under an entry belong to it")
	}
	if _, twice := topics["/skills"]; twice {
		t.Error("a command is in the help once, with its line")
	}
}

func TestTypingInTheHelpSearchesKeysAndCommands(t *testing.T) {
	d := newDriver(t, 100)
	d.open()
	d.level5()
	d.key("?")
	d.wantView("Keys · type to search all help")
	d.typeText("sidbar") // a letter forgotten
	d.wantView("Help", "/sidebar", "Ctrl-B sidebar")
	d.wantNotView("/rename")
	d.key("enter")
	if d.m.ta.Value() != "/sidebar " {
		t.Errorf("the first command is not in the message box: %q", d.m.ta.Value())
	}
	d.m.ta.SetValue("")

	// A key is there to be read, whole, also where its row is cut.
	d.command("/help rsvg")
	d.wantView("SVG's source") // the end of a long line
	d.key("enter")
	if d.m.mode != modePicker || d.m.ta.Value() != "" {
		t.Error("Enter on a key does nothing")
	}
	d.key("esc")
	if d.m.mode != modeChat {
		t.Error("Esc closes the help")
	}
}

func TestHelpFindsACommandTheServerCannotServeByItsLine(t *testing.T) {
	d := newDriver(t, 120)
	d.open()
	d.m.info = &client.Info{API: 1}
	d.command("/help revoke") // a word of its line, which the reason replaces
	d.wantView("/shares", "unavailable: The server is too old")
}
