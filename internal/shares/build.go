package shares

import (
	"errors"
	"strings"

	"github.com/snonux/assistants/internal/sessions"
)

// MaxText is the most text one share holds.
const MaxText = 5 << 20

// maxPhotos and maxPhotoBytes bound the pictures of one share; what is
// over is shown as "[photo]" like a picture that was not copied.
const (
	maxPhotos     = 40
	maxPhotoBytes = 100 << 20
)

// ErrTooLarge is returned for a snapshot over MaxText.
var ErrTooLarge = errors.New("this chat is too long to share (5 MB of text): share some of its messages instead")

// ErrEmpty is returned when nothing of the selection can be shared.
var ErrEmpty = errors.New("there is no message to share in this selection")

// Options say what goes into a snapshot.
type Options struct {
	// Entries are the ids of the messages to share; nil shares the
	// whole chat. They are taken in the chat's order.
	Entries []string
	// ModelName gives the display name of the model that wrote an
	// assistant message.
	ModelName func(msg []byte) string
	// Photo loads a picture of a message by its upload id; nil when
	// pictures are not to be copied. It returns nil for one it cannot
	// give.
	Photo func(uploadID string) []byte
	// Redact maps strings that must not appear in public text to what
	// stands there instead: the ids of the bot and the chat, the path
	// of the bot's directory.
	Redact map[string]string
}

// Build makes the public messages of a session, and the pictures to
// copy. It is an allowlist: from a user message its text (the
// attachment note is already cut off and turned into data by
// sessions.Lean, and that data is not passed on, except to load
// pictures) and from an assistant message its text blocks. Thinking,
// tool calls, tool results, bash output, compaction summaries, system
// and custom messages have no way into the result.
func Build(sess *sessions.Session, opt Options) ([]Message, [][]byte, error) {
	b := &builder{opt: opt, want: selection(opt.Entries)}
	for _, e := range sess.Entries {
		if e.Type != "message" || (b.want != nil && !b.want[e.ID]) {
			continue
		}
		switch sessions.Role(e.Message) {
		case "user":
			b.user(e)
		case "assistant":
			b.assistant(e)
		}
		if b.size > MaxText {
			return nil, nil, ErrTooLarge
		}
	}
	if len(b.out) == 0 {
		return nil, nil, ErrEmpty
	}
	return b.out, b.photos, nil
}

func selection(ids []string) map[string]bool {
	if ids == nil {
		return nil
	}
	want := map[string]bool{}
	for _, id := range ids {
		want[id] = true
	}
	return want
}

type builder struct {
	opt        Options
	want       map[string]bool
	out        []Message
	photos     [][]byte
	photoBytes int
	size       int
}

// clean is the text as it may be shown: without the note of attached
// files, should one have survived (Lean leaves a note it cannot read in
// full where it is), and without the strings to redact.
func (b *builder) clean(text string) string {
	if at := strings.Index(text, strings.TrimSpace(sessions.NoteStart)); at >= 0 {
		text = text[:at]
	}
	for secret, shown := range b.opt.Redact {
		if secret != "" {
			text = strings.ReplaceAll(text, secret, shown)
		}
	}
	return strings.TrimSpace(text)
}

func (b *builder) user(e sessions.Entry) {
	msg := Message{Role: "user", Text: b.clean(sessions.Text(e.Message)), Photos: []int{}}
	for _, a := range sessions.Attachments(e.Message) {
		if a.Kind != "image" {
			continue // other files are never part of a share
		}
		if n, ok := b.copyPhoto(a.ID); ok {
			msg.Photos = append(msg.Photos, n)
		} else {
			msg.Text = strings.TrimSpace(msg.Text + "\n\n[photo]")
		}
	}
	if msg.Text == "" && len(msg.Photos) == 0 {
		return
	}
	b.add(msg)
}

// copyPhoto takes a picture into the share and returns its number.
func (b *builder) copyPhoto(uploadID string) (int, bool) {
	if b.opt.Photo == nil || len(b.photos) >= maxPhotos {
		return 0, false
	}
	data := b.opt.Photo(uploadID)
	if ImageType(data) == "" || b.photoBytes+len(data) > maxPhotoBytes {
		return 0, false
	}
	b.photos = append(b.photos, data)
	b.photoBytes += len(data)
	return len(b.photos) - 1, true
}

// assistant adds an answer's text. An answer that used tools is several
// messages in the session, some of them tool calls only; their texts
// are joined into one message, as the reader saw one answer.
func (b *builder) assistant(e sessions.Entry) {
	text := b.clean(sessions.Text(e.Message))
	if text == "" {
		return
	}
	model := ""
	if b.opt.ModelName != nil {
		model = b.opt.ModelName(e.Message)
	}
	if n := len(b.out); n > 0 && b.out[n-1].Role == "assistant" && b.out[n-1].Model == model {
		b.out[n-1].Text += "\n\n" + text
		b.size += len(text)
		return
	}
	b.add(Message{Role: "assistant", Text: text, Model: model, Photos: []int{}})
}

func (b *builder) add(m Message) {
	b.out = append(b.out, m)
	b.size += len(m.Text)
}
