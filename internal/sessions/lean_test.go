package sessions

import (
	"encoding/json"
	"strings"
	"testing"
)

const noteID = "11111111-2222-3333-4444-555555555555"

func TestLeanUserMessage(t *testing.T) {
	note := "[Attached files:\n- /home/agent/uploads/" + noteID + "/cat.png (image, shown to you with this message)\n" +
		"- /home/agent/uploads/" + noteID + "/a.pdf (its text is in /home/agent/uploads/" + noteID + "/a.pdf.extracted.txt)\n" +
		"- /home/agent/uploads/" + noteID + "/x.bin]"
	in, _ := json.Marshal(map[string]any{"role": "user", "timestamp": 1766000000123, "content": []any{
		map[string]any{"type": "text", "text": "what is this?\n\n" + note},
		map[string]any{"type": "image", "mimeType": "image/png", "data": strings.Repeat("A", 5000)},
	}})
	out := Lean(in)
	if len(out) > 600 || strings.Contains(string(out), "AAAA") {
		t.Fatalf("image data survived: %d bytes", len(out))
	}
	var msg struct {
		Timestamp   json.Number
		Content     []map[string]any
		Attachments []Attachment
	}
	if err := json.Unmarshal(out, &msg); err != nil {
		t.Fatal(err)
	}
	if len(msg.Content) != 1 || msg.Content[0]["text"] != "what is this?" {
		t.Errorf("content: %v", msg.Content)
	}
	want := []Attachment{{noteID, "cat.png", "image"}, {noteID, "a.pdf", "document"}, {noteID, "x.bin", "file"}}
	if len(msg.Attachments) != 3 || msg.Attachments[0] != want[0] || msg.Attachments[1] != want[1] || msg.Attachments[2] != want[2] {
		t.Errorf("attachments: %+v", msg.Attachments)
	}
	if msg.Timestamp.String() != "1766000000123" {
		t.Errorf("timestamp rewritten: %s", msg.Timestamp)
	}
	if Text(out) != "what is this?" {
		t.Errorf("Text = %q", Text(out))
	}
}

func TestLeanLeavesOtherThingsAlone(t *testing.T) {
	plain := json.RawMessage(`{"role":"assistant","content":[{"type":"text","text":"hi"}]}`)
	if string(Lean(plain)) != string(plain) {
		t.Error("a message without image or note was rewritten")
	}
	// A user who types something that looks like the note, but is not.
	typed := json.RawMessage(`{"role":"user","content":"see [Attached files:\nnot a list]"}`)
	var msg struct{ Content string }
	_ = json.Unmarshal(Lean(typed), &msg)
	if !strings.Contains(msg.Content, "not a list") {
		t.Errorf("text lost: %q", msg.Content)
	}
	// An image inside an event's tool result: data out, block stays.
	event := json.RawMessage(`{"type":"tool_execution_end","result":{"content":[{"type":"image","mimeType":"image/png","data":"QUJD"}]}}`)
	out := string(Lean(event))
	if strings.Contains(out, "QUJD") || !strings.Contains(out, `"omitted":true`) {
		t.Errorf("tool image: %s", out)
	}
}

func TestPlainPreview(t *testing.T) {
	got := clip(plain("# The Sea\n\n**Bold** and `code` and a_b\n> quoted"), 120)
	if got != "The Sea Bold and code and a_b quoted" {
		t.Errorf("preview %q", got)
	}
}

// The clients label each answer with its model: pi's provider and model
// of an assistant message must come through, in the rewritten form too
// (the event here holds an image, so Lean decodes and encodes it).
func TestLeanKeepsWhoAnswered(t *testing.T) {
	in := []byte(`{"type":"message_end","message":{"role":"assistant","provider":"ollama-cloud","model":"gemma4:31b-cloud",` +
		`"content":[{"type":"text","text":"hi"},{"type":"image","mimeType":"image/png","data":"AAAA"}]}}`)
	var ev struct {
		Message struct{ Provider, Model string }
	}
	if err := json.Unmarshal(Lean(in), &ev); err != nil {
		t.Fatal(err)
	}
	if ev.Message.Provider != "ollama-cloud" || ev.Message.Model != "gemma4:31b-cloud" {
		t.Errorf("lost: %+v", ev.Message)
	}
}

// A prompt template's arguments arrive joined by spaces, the note with
// them: the files of a "/nutrition" message must still be found.
func TestSplitNoteOnOneLine(t *testing.T) {
	id1, id2 := "0419c7b2-d065-40c8-b405-b836505d5b27", "4c4a33b0-082c-4bb1-879f-239d7767b843"
	text := "Estimate this food. [Attached files: - /home/agent/uploads/" + id1 +
		"/lunch.jpg (image, shown to you with this message) - /home/agent/uploads/" + id2 +
		"/menu.pdf (its text is in /home/agent/uploads/" + id2 + "/menu.pdf.txt) - /home/agent/uploads/" + id1 + "/raw.bin]"
	rest, files := splitNote(text)
	if rest != "Estimate this food." || len(files) != 3 {
		t.Fatalf("%q %+v", rest, files)
	}
	want := []Attachment{{ID: id1, Name: "lunch.jpg", Kind: "image"}, {ID: id2, Name: "menu.pdf", Kind: "document"}, {ID: id1, Name: "raw.bin", Kind: "file"}}
	for i, w := range want {
		if files[i] != w {
			t.Errorf("file %d: %+v, want %+v", i, files[i], w)
		}
	}
	// Text that only looks like a note stays text.
	for _, other := range []string{
		"see [Attached files: none]",
		"[Attached files: - /home/agent/uploads/" + id1 + "/a.jpg and some words]",
	} {
		if rest, files := splitNote(other); rest != other || files != nil {
			t.Errorf("%q was split: %q %+v", other, rest, files)
		}
	}
}
