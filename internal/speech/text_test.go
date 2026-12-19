package speech

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"
)

// The cases are shared with the web UI and the Android app.
func TestSharedSpeechCases(t *testing.T) {
	data, err := os.ReadFile("../../testdata/speech_cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Name     string   `json:"name"`
		Markdown string   `json:"markdown"`
		Speech   []string `json:"speech"`
	}
	if err := json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	if len(cases) < 20 {
		t.Fatalf("only %d cases", len(cases))
	}
	for _, c := range cases {
		if got := Text(c.Markdown); !reflect.DeepEqual(got, c.Speech) {
			t.Errorf("%s:\n got %q\nwant %q", c.Name, got, c.Speech)
		}
	}
}
