package browser

import "testing"

func TestJSONBodyRequiresOneCompleteValue(t *testing.T) {
	sent := map[string]bool{"blue": true}
	for _, tt := range []struct {
		name string
		body string
		hold bool
	}{
		{name: "one value and whitespace", body: "[\"blue\"]\n\t "},
		{name: "second JSON value", body: `["blue"] null`, hold: true},
		{name: "trailing punctuation", body: `["blue"]]`, hold: true},
		{name: "incomplete first value", body: `["blue"`, hold: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := unknownJSONText([]byte(tt.body), sent, nil); got != tt.hold {
				t.Errorf("requires confirmation = %t, want %t", got, tt.hold)
			}
		})
	}
}
