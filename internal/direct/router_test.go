package direct

import (
	"strings"
	"testing"
)

func TestCompletion(t *testing.T) {
	const text = "data: \"invalid\"\n"
	const first = "data: {\"choices\":[{\"delta\":{\"content\":\"word\"}}]}\n\n"
	const done = "data: [DONE]\n"
	var b strings.Builder
	delta := func(s string) { b.WriteString(s) }
	if err := readAnswer(strings.NewReader(": comment\n"+first+first+done), delta); err != nil || b.String() != "wordword" {
		t.Fatalf("completion: %q, %v", b.String(), err)
	}
	for _, stream := range []string{first, done, text + done, first + "data: {\"error\":{\"message\":\"private\"}}\n" + done, first + "data: {\"choices\":[{\"finish_reason\":\"error\"}]}\n" + done} {
		if err := readAnswer(strings.NewReader(stream), delta); err == nil || strings.Contains(err.Error(), "private") {
			t.Errorf("bad stream error: %v", err)
		}
	}
}
