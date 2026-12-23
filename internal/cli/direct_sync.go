package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"slices"
	"strings"

	"git.buetow.org/assistants/internal/bots"
	"git.buetow.org/assistants/internal/client"
	"git.buetow.org/assistants/internal/sessions"
)

// interruptibleSync lets Ctrl-C end a sync that hangs. Without a handler
// the key would end the process, and the turns with it. What was confirmed
// stays synced, and the next /sync repeats the rest under the same IDs.
func (s *directSession) interruptibleSync(arg string, out io.Writer) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	return askError(s.sync(ctx, arg, out))
}

// sync is /sync, the only thing that imports the conversation. The
// argument names a bot while the session has none. After that it is the
// user's answer to what the previous /sync reported: merge, branch or new.
func (s *directSession) sync(ctx context.Context, arg string, out io.Writer) error {
	if len(s.turns) == 0 {
		return errors.New("no completed turns")
	}
	c, err := connect()
	if err != nil {
		return err
	}
	if c.URL != s.server {
		return errors.New("server changed during this session")
	}
	if s.bot.ID == "" {
		if err := s.chooseSyncBot(ctx, c, arg); err != nil {
			return err
		}
		arg = ""
	}
	resolution, err := s.syncChoice(arg)
	if err != nil {
		return err
	}
	return s.importTurns(ctx, c, resolution, out)
}

// chooseSyncBot gives a session started without -b its destination, so
// that its turns need not be lost. The list comes from the server: it is
// needed now anyway, and there may be no cache. The persona is left out
// because it would change the assistant in the middle of the chat.
func (s *directSession) chooseSyncBot(ctx context.Context, c *client.Client, name string) error {
	list, err := c.BotsContext(ctx)
	if err != nil {
		return err
	}
	if name == "" {
		names := make([]string, len(list))
		for i, b := range list {
			names[i] = b.Name
		}
		return errors.New("choose where to save this chat with /sync <bot>: " + strings.Join(names, ", "))
	}
	b, err := client.PickBot(list, name)
	if err != nil {
		return err
	}
	s.bot.ID, s.bot.Name = b.ID, b.Name
	return nil
}

// syncChoice checks the argument against what the last /sync reported.
// A choice without its question is refused: "new" would duplicate a
// saved chat, and a merge needs the server entry the user has seen.
func (s *directSession) syncChoice(arg string) (string, error) {
	switch {
	case arg == "":
		return "", nil
	case (arg == "merge" || arg == "branch") && s.expected != "":
		return arg, nil
	case arg == "new" && s.missing:
		// The server's receipts still map the old IDs to the deleted
		// chat. New IDs make this a new import; they are kept in turns,
		// so a retry of this one is recognized again.
		for i := range s.turns {
			s.turns[i].ID = bots.NewID()
		}
		s.chat, s.base, s.synced, s.missing = "", "", 0, false
		return "", nil
	case arg == "merge" || arg == "branch" || arg == "new":
		return "", fmt.Errorf("nothing to resolve with %s: type /sync", arg)
	}
	return "", errors.New("this chat already belongs to " + s.bot.Name + ": type /sync")
}

// importTurns sends the unsynced turns in order. Each keeps its original
// ID, so a lost acknowledgement cannot duplicate the prompt. A resolution
// is for the first turn only: the rest continue from its receipt.
func (s *directSession) importTurns(ctx context.Context, c *client.Client, resolution string, out io.Writer) error {
	for s.synced < len(s.turns) {
		x := s.turns[s.synced]
		x.Chat, x.Base = s.chat, s.base
		if resolution != "" {
			x.Resolution, x.Expected = resolution, s.expected
		}
		ack, err := c.Import(ctx, s.bot.ID, x)
		if err != nil {
			return s.syncProblem(ctx, c, err, out)
		}
		if ack.Chat == "" || ack.Revision != x.ID {
			return errors.New("server did not confirm the import")
		}
		s.chat, s.base = ack.Chat, ack.Revision
		s.synced++
		resolution, s.expected, s.missing = "", "", false
	}
	return nil
}

// syncProblem turns the refusals only the user can settle into a
// question that names the command for each answer. The turns stay.
func (s *directSession) syncProblem(ctx context.Context, c *client.Client, cause error, out io.Writer) error {
	var api *client.Error
	if !errors.As(cause, &api) {
		return cause
	}
	switch {
	case api.Code == "conflict" && s.chat != "":
		sess, err := c.MessagesContext(ctx, s.bot.ID, s.chat)
		if err != nil {
			return err
		}
		if len(sess.Entries) == 0 {
			return cause
		}
		s.showConflict(sess.Entries, out)
		// The server applies the choice only while this is still its
		// newest entry, so nothing unseen is merged over.
		s.expected = sess.Entries[len(sess.Entries)-1].ID
		return errors.New("the server chat continued without these turns: /sync merge adds them at its end, /sync branch saves them as a separate chat")
	case api.Code == "not_found" && s.chat != "":
		s.missing, s.expected = true, ""
		return errors.New("the server chat is gone: /sync new saves the whole conversation to a new chat")
	case api.Code == "not_found":
		// Without a chat it is the bot that is missing. Forgetting it
		// lets /sync <bot> pick another one.
		name := s.bot.Name
		s.bot.ID, s.shellChat = "", ""
		return errors.New(name + " is no longer on the server: choose another bot with /sync <bot>")
	}
	return cause
}

// showConflict prints both continuations since the last common entry.
func (s *directSession) showConflict(entries []sessions.Entry, out io.Writer) {
	i := slices.IndexFunc(entries, func(e sessions.Entry) bool { return e.ID == s.base })
	fmt.Fprintln(out, "On the server:")
	for _, e := range entries[i+1:] {
		role := sessions.Role(e.Message)
		if text := sessions.Text(e.Message); text != "" && (role == "user" || role == "assistant") {
			fmt.Fprintf(out, "  %s: %s\n", role, syncExcerpt(text))
		}
	}
	fmt.Fprintln(out, "Not synced yet:")
	for _, x := range s.turns[s.synced:] {
		fmt.Fprintf(out, "  user: %s\n  assistant: %s\n", syncExcerpt(x.Prompt), syncExcerpt(x.Answer))
	}
}

// syncExcerpt is one line of a message, enough to recognize it by.
func syncExcerpt(text string) string {
	r := []rune(strings.Join(strings.Fields(client.Printable(text)), " "))
	if len(r) > 160 {
		return string(r[:160]) + "…"
	}
	return string(r)
}
