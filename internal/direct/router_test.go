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
	if err := streamReply(strings.NewReader(": comment\n"+first+first+done), delta, &message{}); err != nil || b.String() != "wordword" {
		t.Fatalf("completion: %q, %v", b.String(), err)
	}
	for _, stream := range []string{first, done, text + done, first + "data: {\"error\":{\"message\":\"private\"}}\n" + done, first + "data: {\"choices\":[{\"finish_reason\":\"error\"}]}\n" + done} {
		if err := streamReply(strings.NewReader(stream), delta, &message{}); err == nil || strings.Contains(err.Error(), "private") {
			t.Errorf("bad stream error: %v", err)
		}
	}
}

func TestStreamedLaptopCalls(t *testing.T) {
	const stream = `data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"one","type":"function","function":{"name":"local_read","arguments":"{\"path\":"}}]}}]}
data: {"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"\"notes\"}"}}]},"finish_reason":"tool_calls"}]}
data: [DONE]
`
	var m message
	if err := streamReply(strings.NewReader(stream), func(string) {}, &m); err != nil || len(m.Calls) != 1 || m.Calls[0].Function.Arguments != `{"path":"notes"}` {
		t.Fatal(err, m)
	}
	for _, bad := range []string{strings.Replace(stream, "tool_calls\"}]}", "length\"}]}", 1), strings.Replace(stream, "[DONE]", "", 1)} {
		if streamReply(strings.NewReader(bad), func(string) {}, &message{}) == nil {
			t.Fatal("accepted incomplete call")
		}
	}
}
