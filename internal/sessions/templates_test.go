package sessions

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

const (
	endTemplate    = "---\ndescription: Nutrients\nargument-hint: \"[what]\"\n---\nUse the `nutrition` skill to estimate this food. If nothing is attached, ask me.\n\n$@\n"
	middleTemplate = "---\ndescription: Deep research\n---\nDo deep research on this question and write a report: $@\n\nFollow the steps, one tool call at a time.\n"
)

func mustTemplate(t *testing.T, name, content string) Template {
	t.Helper()
	tpl, ok := ParseTemplate(name, content)
	if !ok {
		t.Fatalf("template %s not usable", name)
	}
	return tpl
}

// expand is what pi does with "$@"-style templates, for the tests.
func expand(content, args string) string {
	return placeholder.ReplaceAllLiteralString(templateBody(content), args)
}

func TestUnexpand(t *testing.T) {
	known := []Template{mustTemplate(t, "deepresearch", middleTemplate), mustTemplate(t, "nutrition", endTemplate),
		mustTemplate(t, "twice", "Compare $ARGUMENTS with the others.\n\nAgain, the subject is: $@"),
		mustTemplate(t, "translate", "Translate the word $1 into the language $2, please."),
		mustTemplate(t, "plain", "Show me everything you remember.")}
	note := "[Attached files: - /home/agent/uploads/" + noteID + "/meal.jpg (image, shown to you with this message)]"
	cases := []struct{ text, want string }{
		{expand(middleTemplate, "why is the sky blue"), "/deepresearch why is the sky blue"},
		{expand(middleTemplate, ""), "/deepresearch"},
		{expand(middleTemplate, "first line second line: with $@ and \n\nFollow in it"), "/deepresearch first line second line: with $@ and \n\nFollow in it"},
		{expand(endTemplate, "two eggs"), "/nutrition two eggs"},
		{expand(endTemplate, ""), "/nutrition"},
		{"Use the `nutrition` skill to estimate this food. If nothing is attached, ask me.", "/nutrition"}, // the blank end trimmed
		{expand(endTemplate, "line one\nline two"), "/nutrition line one\nline two"},
		{expand(endTemplate, note), "/nutrition " + note},
		{"Compare a b with the others.\n\nAgain, the subject is: a b", "/twice a b"},
		{"Translate the word Haus into the language English, please.", "/translate Haus English"},
		{"Translate the word Haus into the language , please.", "/translate Haus"},
		{"Show me everything you remember.", "/plain"},
	}
	for _, c := range cases {
		if got := Unexpand(c.text, known); got != c.want {
			t.Errorf("Unexpand(%q) = %q, want %q", c.text, got, c.want)
		}
	}
	for _, other := range []string{
		"why is the sky blue",
		"Do deep research on this question and write a report: x\n\nFollow the steps.",                          // the template was edited since
		"do deep research on this question and write a report: x\n\nFollow the steps, one tool call at a time.", // not the prefix
		"Compare a with the others.\n\nAgain, the subject is: b",                                                // one placeholder, two values
		"Translate the word big house into the language English, please.",                                       // a quoted argument: not recognised
		"Translate the word  into the language English, please.",                                                // $2 without $1
		"",
	} {
		if got := Unexpand(other, known); got != other {
			t.Errorf("Unexpand(%q) = %q, want it left alone", other, got)
		}
	}
}

func TestParseTemplateRefuses(t *testing.T) {
	for _, content := range []string{"$@", "---\ndescription: x\n---\nDo: $@", "Review this with a focus on ${1:-correctness} and care.", "Take the rest of it: ${@:2} and go on."} {
		if _, ok := ParseTemplate("x", content); ok {
			t.Errorf("template %q must not be recognised", content)
		}
	}
}

// Lean gives the typed command, with the attachment note as data,
// wherever the template put the arguments, and agrees for a session
// entry and a live event.
func TestLeanUnexpands(t *testing.T) {
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "nutrition.md"), []byte(endTemplate), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "deepresearch.md"), []byte(middleTemplate), 0o644)
	UseTemplates(dir)
	t.Cleanup(func() { UseTemplates("") })
	note := "[Attached files: - /home/agent/uploads/" + noteID + "/meal.jpg (image, shown to you with this message)]"
	cases := []struct {
		text, want string
		files      int
	}{
		{expand(endTemplate, note), "/nutrition", 1},
		{expand(endTemplate, "two eggs "+note), "/nutrition two eggs", 1},
		{expand(middleTemplate, "what is this "+note), "/deepresearch what is this", 1},
		{expand(middleTemplate, "why is the sky blue"), "/deepresearch why is the sky blue", 0},
		{"just a question", "just a question", 0},
	}
	for _, c := range cases {
		msg, _ := json.Marshal(map[string]any{"role": "user", "content": []any{
			map[string]any{"type": "text", "text": c.text}, map[string]any{"type": "image", "data": "QUJD"}}})
		out := Lean(msg)
		if Text(out) != c.want || len(Attachments(out)) != c.files {
			t.Errorf("entry %q: text %q, %d files", c.want, Text(out), len(Attachments(out)))
		}
		if again := Lean(out); Text(again) != c.want || len(Attachments(again)) != c.files {
			t.Errorf("a second Lean changed %q to %q", c.want, Text(again))
		}
		plain, _ := json.Marshal(map[string]any{"role": "user", "content": c.text})
		event := Lean(json.RawMessage(`{"type":"message_end","message":` + string(plain) + `}`))
		var ev struct{ Message json.RawMessage }
		_ = json.Unmarshal(event, &ev)
		if Text(ev.Message) != c.want || len(Attachments(ev.Message)) != c.files {
			t.Errorf("event %q: text %q", c.want, Text(ev.Message))
		}
	}
	// An assistant that quotes the template is not a user who sent it.
	quote, _ := json.Marshal(map[string]any{"role": "assistant", "content": expand(endTemplate, "")})
	if string(Lean(quote)) != string(quote) {
		t.Error("an assistant message was rewritten")
	}
}
