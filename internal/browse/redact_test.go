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
	sess := &session{secrets: []string{`Blue "Sky"`, "true", "MASKED", "fields", "origin", "POST"}}
	got := sess.scrubRequests(json.RawMessage(`[{"origin":"https://example.test","path":"/true","method":"POST","fields":[{"label":"Report: blue \"sky\"","value":"hello","masked":true}],"files":["TRUE.txt"],"other_fields":["true","count"]}]`))
	var requests []struct {
		Origin, Method, Path string
		Fields               []struct {
			Label, Value string
			Masked       bool
		}
		Files       []string
		OtherFields []string `json:"other_fields"`
	}
	if err := json.Unmarshal(got, &requests); err != nil {
		t.Fatal("redaction broke the confirmation JSON")
	}
	if len(requests) != 1 || requests[0].Origin != "https://example.test" ||
		requests[0].Method != "POST" || requests[0].Path != "/••••••" ||
		len(requests[0].Fields) != 1 || requests[0].Fields[0].Label != "Report: ••••••" ||
		requests[0].Fields[0].Value != "hello" || !requests[0].Fields[0].Masked {
		t.Error("redaction failed to preserve the confirmation structure and ordinary text")
		return
	}
	if len(requests[0].Files) != 1 || requests[0].Files[0] != "••••••.txt" ||
		len(requests[0].OtherFields) != 2 || requests[0].OtherFields[0] != "••••••" || requests[0].OtherFields[1] != "count" {
		t.Error("redaction failed for the other display fields")
	}
}

func TestSessionScrubsWithoutChangingUntrustedTags(t *testing.T) {
	sess := &session{secrets: []string{"Web Page"}}
	got := sess.scrub("<untrusted-content source=\"web page\">\nThe label is web page.\n</untrusted-content>")
	if got != "<untrusted-content source=\"web page\">\nThe label is ••••••.\n</untrusted-content>" {
		t.Error("redaction failed to preserve the untrusted tags")
	}
}
