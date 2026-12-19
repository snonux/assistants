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
//   - with a user message that is the expansion of a prompt template
//     as the user typed it, "/nutrition" (see templates.go).
//
// JSON without an image, a note or a user message is returned
// untouched.
func Lean(raw json.RawMessage) json.RawMessage {
	known := templates()
	// (pi writes its JSON without spaces. A user message written
	// otherwise keeps its expanded text, which is no harm.)
	user := len(known) > 0 && bytes.Contains(raw, []byte(`"role":"user"`))
	if !user && !bytes.Contains(raw, []byte(`"image"`)) && !bytes.Contains(raw, []byte(`[Attached files:`)) {
		return raw
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber() // keep timestamps and token counts as written
	var v any
	if dec.Decode(&v) != nil {
		return raw
	}
	changed := false
	v = lean(v, known, &changed)
	if !changed {
		return raw // as written: nothing to re-encode
	}
	out, err := json.Marshal(v)
	if err != nil {
		return raw
	}
	return out
}

// lean works on the decoded JSON in place and sets changed when it
// altered anything.
func lean(v any, known []Template, changed *bool) any {
	switch t := v.(type) {
	case []any:
		for i := range t {
			t[i] = lean(t[i], known, changed)
		}
	case map[string]any:
		if t["type"] == "image" {
			if _, ok := t["data"]; ok {
				delete(t, "data")
				t["omitted"] = true
				*changed = true
			}
			return t
		}
		for k, child := range t {
			t[k] = lean(child, known, changed)
		}
		if t["role"] == "user" && leanUser(t, known) {
			*changed = true
		}
	}
	return v
}

// maxTyped bounds the text that is compared with the templates: a
// pasted book is not a slash command.
const maxTyped = 64 << 10

// userText prepares one text of a user message for the clients: a
// template's expansion becomes what was typed, and the attachment note
// is cut off. The template comes first: pi put the note, which was
// typed text to it, where the template has its placeholder, and that
// is not always the end.
func userText(text string, known []Template) (string, []Attachment) {
	if len(text) <= maxTyped {
		text = Unexpand(text, known)
	}
	return splitNote(text)
}

// leanUser gives a user message its typed text and moves its
// attachment note into data. It reports whether it changed the message.
func leanUser(msg map[string]any, known []Template) bool {
	switch content := msg["content"].(type) {
	case string:
		text, list := userText(content, known)
		if list != nil {
			msg["attachments"] = list
		}
		msg["content"] = text
		return text != content
	case []any:
		var found []Attachment
		changed := false
		for _, b := range content {
			block, _ := b.(map[string]any)
			if text, ok := block["text"].(string); ok && block["type"] == "text" {
				rest, list := userText(text, known)
				block["text"], found, changed = rest, append(found, list...), changed || rest != text
			}
		}
		if found == nil {
			return changed
		}
		kept := content[:0]
		for _, b := range content {
			if block, _ := b.(map[string]any); block["type"] != "image" {
				kept = append(kept, b)
			}
		}
		msg["content"], msg["attachments"] = kept, found
		return true
	}
	return false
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
