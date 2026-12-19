package sessions

import (
	"bytes"
	"encoding/json"
	"path"
	"regexp"
	"strings"
)

// Attachment is a file the user sent with a message.
type Attachment struct {
	ID   string `json:"id"` // the upload's id: GET /api/uploads/{id} returns the file
	Name string `json:"name"`
	Kind string `json:"kind"` // image, document, file
}

// NoteStart opens the note that package uploads appends to a prompt to
// tell the model where the attached files are.
const NoteStart = "[Attached files:\n"

// noteStart finds the note without its line break, and noteEntry one
// file of it: pi joins a prompt template's arguments with single
// spaces, so a note sent with /nutrition arrives on one line.
const noteStart = "[Attached files:"

var noteEntry = regexp.MustCompile(`- \S*/uploads/([0-9a-f-]{36})/(\S+?)(?: \(([^()]*)\))?(?:\s+|$)`)

// Lean returns a message, or an event that holds one, as clients get
// it:
//
//   - without the base64 data of images. pi stores every image inline;
//     a chat with five photos would otherwise send megabytes with every
//     history load and every replay. An image block keeps its type and
//     gets "omitted": true.
//   - with a user message's attachment note cut from its text and given
//     as data: "attachments": [{id, name, kind}]. The images of such a
//     message are dropped altogether, the attachments name them.
//
// JSON without an image or a note is returned untouched.
func Lean(raw json.RawMessage) json.RawMessage {
	if !bytes.Contains(raw, []byte(`"image"`)) && !bytes.Contains(raw, []byte(`[Attached files:`)) {
		return raw
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber() // keep timestamps and token counts as written
	var v any
	if dec.Decode(&v) != nil {
		return raw
	}
	out, err := json.Marshal(lean(v))
	if err != nil {
		return raw
	}
	return out
}

func lean(v any) any {
	switch t := v.(type) {
	case []any:
		for i := range t {
			t[i] = lean(t[i])
		}
	case map[string]any:
		if t["type"] == "image" {
			if _, ok := t["data"]; ok {
				delete(t, "data")
				t["omitted"] = true
			}
			return t
		}
		for k, child := range t {
			t[k] = lean(child)
		}
		if t["role"] == "user" {
			leanUser(t)
		}
	}
	return v
}

// leanUser moves the attachment note of a user message into data.
func leanUser(msg map[string]any) {
	switch content := msg["content"].(type) {
	case string:
		text, list := splitNote(content)
		if list != nil {
			msg["content"], msg["attachments"] = text, list
		}
	case []any:
		var found []Attachment
		for _, b := range content {
			block, _ := b.(map[string]any)
			if text, ok := block["text"].(string); ok && block["type"] == "text" {
				rest, list := splitNote(text)
				if list != nil {
					block["text"], found = rest, append(found, list...)
				}
			}
		}
		if found == nil {
			return
		}
		kept := content[:0]
		for _, b := range content {
			if block, _ := b.(map[string]any); block["type"] != "image" {
				kept = append(kept, b)
			}
		}
		msg["content"], msg["attachments"] = kept, found
	}
}

// splitNote cuts the attachment note off a prompt's text.
func splitNote(text string) (string, []Attachment) {
	at := strings.LastIndex(text, noteStart)
	if at < 0 || !strings.HasSuffix(text, "]") {
		return text, nil
	}
	body := strings.TrimSpace(strings.TrimSuffix(text[at+len(noteStart):], "]"))
	entries := noteEntry.FindAllStringSubmatch(body, -1)
	if len(entries) == 0 || strings.TrimSpace(noteEntry.ReplaceAllString(body, "")) != "" {
		return text, nil // not our note, or not only our note: leave the text alone
	}
	var list []Attachment
	for _, m := range entries {
		kind := "file"
		switch {
		case strings.HasPrefix(m[3], "image"):
			kind = "image"
		case strings.HasPrefix(m[3], "its text is in"):
			kind = "document"
		}
		list = append(list, Attachment{ID: m[1], Name: path.Base(m[2]), Kind: kind})
	}
	return strings.TrimSpace(text[:at]), list
}

// Attachments returns the files of a user message as Lean left them:
// the "attachments" it made of the note. Nil for a message without.
func Attachments(msg json.RawMessage) []Attachment {
	var m struct {
		Attachments []Attachment `json:"attachments"`
	}
	_ = json.Unmarshal(msg, &m)
	return m.Attachments
}
