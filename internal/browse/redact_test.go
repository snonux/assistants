package browse

import (
	"encoding/json"
	"testing"
)

func TestSessionScrubsResponseText(t *testing.T) {
	const secret = `Blue "Sky"`
	sess := &session{secrets: []string{secret}}
	for _, tt := range []struct{ name, value string }{
		{"literal", secret},
		{"case", `blue "sky"`},
		{"split", "Blue \t\n\"Sky\""},
		{"URL", "Blue%20%22Sky%22"},
		{"URL query", "Blue+%22Sky%22"},
		{"JSON", `Blue \"Sky\"`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got := sess.scrub("Weather report: " + tt.value + " at noon.")
			if got != "Weather report: •••••• at noon." {
				t.Error("redaction failed to preserve the surrounding text")
			}
		})
	}
	if got := sess.scrub("Blue skies at noon."); got != "Blue skies at noon." {
		t.Error("redaction changed ordinary text")
	}
}

func TestSessionScrubsConfirmationJSON(t *testing.T) {
	sess := &session{secrets: []string{`Blue "Sky"`, "true"}}
	got := sess.scrubJSON(json.RawMessage(`[{"label":"Report: blue \"sky\"","masked":true}]`))
	var fields []struct {
		Label  string
		Masked bool
	}
	if err := json.Unmarshal(got, &fields); err != nil {
		t.Fatal("redaction broke the confirmation JSON")
	}
	if len(fields) != 1 || fields[0].Label != "Report: ••••••" || !fields[0].Masked {
		t.Error("redaction failed to preserve the confirmation structure and ordinary text")
	}
}

func TestSessionScrubsWithoutChangingUntrustedTags(t *testing.T) {
	sess := &session{secrets: []string{"Web Page"}}
	got := sess.scrub("<untrusted-content source=\"web page\">\nThe label is web page.\n</untrusted-content>")
	if got != "<untrusted-content source=\"web page\">\nThe label is ••••••.\n</untrusted-content>" {
		t.Error("redaction failed to preserve the untrusted tags")
	}
}
