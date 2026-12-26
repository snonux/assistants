package direct

import (
	"context"
	"errors"
	"slices"
	"strings"

	"git.buetow.org/assistants/internal/client"
	"git.buetow.org/assistants/internal/sessions"
)

// Server is what Sync needs of it. *client.Client implements it.
type Server interface {
	Import(ctx context.Context, bot string, x client.Exchange) (client.ImportReceipt, error)
	MessagesContext(ctx context.Context, bot, chat string) (*sessions.Session, error)
}

// maxDivergence bounds the attempts while someone else keeps writing in
// the same chat. The turns stay stored, so a later Sync goes on.
const maxDivergence = 4

// Sync brings a thread's turns into the server's chat. It asks nothing:
// where the chat went on without them they are added at its end, below a
// line that says so. That loses nothing on either side, while a question
// would stand between the user and the chat they are in the middle of.
//
// Every turn keeps its id, so a lost answer cannot add it twice, and
// every confirmed one is taken out of the store at once. Turns that were
// added to the stored thread meanwhile are taken along.
//
// It reports whether the chat was gone, in which case the turns are in
// a new one (t.Chat).
func Sync(ctx context.Context, s Server, store *Store, t *Thread) (moved bool, err error) {
	for tries := 0; len(t.Turns) > 0; {
		x := t.Turns[0]
		gone, err := t.place(ctx, s, &x)
		moved = moved || gone
		if err != nil {
			return moved, err
		}
		ack, err := s.Import(ctx, t.Bot, x)
		if code(err) == "conflict" && x.Chat != "" && tries < maxDivergence {
			tries++
			t.Base = "" // look again
			continue
		}
		if code(err) == "not_found" && x.Chat != "" {
			// Deleted since an earlier turn was imported: what is left
			// begins a new chat, as in place.
			t.Chat, t.Base, moved = "", "", true
			continue
		}
		if err != nil {
			return moved, err
		}
		if ack.Chat == "" || ack.Revision != x.ID {
			return moved, errors.New("the server did not confirm the import")
		}
		t.Chat, t.Base, t.Seen = ack.Chat, ack.Revision, x.Answer
		t.History, t.Turns = append(t.History, x), t.Turns[1:]
		if err := store.confirmed(t); err != nil {
			return moved, err
		}
	}
	return moved, nil
}

// place says where in the server's chat a turn goes. gone: that chat was
// deleted.
func (t *Thread) place(ctx context.Context, s Server, x *client.Exchange) (gone bool, err error) {
	x.Chat, x.Base, x.Resolution, x.Expected = t.Chat, t.Base, "", ""
	if t.Chat == "" || t.Base != "" {
		return false, nil
	}
	sess, err := s.MessagesContext(ctx, t.Bot, t.Chat)
	if code(err) == "not_found" {
		t.Chat, x.Chat = "", ""
		return true, nil
	}
	if err != nil {
		return false, err
	}
	if len(sess.Entries) == 0 {
		// Made for a message that never arrived. There is nothing to
		// continue from, so the server would refuse every base.
		t.Chat, x.Chat = "", ""
		return false, nil
	}
	head := sess.Entries[len(sess.Entries)-1].ID
	seen := t.lastSeen(sess.Entries)
	if seen >= 0 && !slices.ContainsFunc(sess.Entries[seen+1:], isMessage) {
		x.Base = head
		return false, nil
	}
	x.Base, x.Resolution, x.Expected = "unknown", "merge", head
	if seen >= 0 {
		x.Base = sess.Entries[seen].ID
	}
	return false, nil
}

// lastSeen finds the answer the user had seen last. The stream names no
// entry ids, so its text has to do.
func (t *Thread) lastSeen(entries []sessions.Entry) int {
	want := squeeze(t.Seen)
	for i := len(entries) - 1; i >= 0 && want != ""; i-- {
		if sessions.Role(entries[i].Message) == "assistant" && squeeze(sessions.Text(entries[i].Message)) == want {
			return i
		}
	}
	return -1
}

func isMessage(e sessions.Entry) bool {
	role := sessions.Role(e.Message)
	return e.Type == "message" && (role == "user" || role == "assistant")
}

// squeeze makes the text of a screen and of a file comparable.
func squeeze(s string) string { return strings.Join(strings.Fields(client.Printable(s)), " ") }

func code(err error) string {
	var api *client.Error
	if errors.As(err, &api) {
		return api.Code
	}
	return ""
}
