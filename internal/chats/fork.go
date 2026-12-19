package chats

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/snonux/assistants/internal/bots"
	"github.com/snonux/assistants/internal/pirpc"
	"github.com/snonux/assistants/internal/sessions"
)

// Branch is the outcome of a fork: the new chat, and the message the
// fork was made at, for the client to put into its composer.
type Branch struct {
	Chat        sessions.Info
	Text        string // the message's text, without the attachment note
	Attachments []sessions.Attachment
}

// branchRE finds the mark of a branch at the end of a name: " (branch)"
// or " (branch 3)".
var branchRE = regexp.MustCompile(` \(branch(?: (\d{1,6}))?\)$`)

// Fork branches a chat at one of its user messages: a new chat with
// the history before that message. The chat itself is not touched.
//
// pi's fork command writes the new session file and then switches the
// process that ran it to the new session. So it never runs on the
// chat's own pi, which clients may be attached to: a helper pi is
// started on the same file for this one command and closed again. It
// only reads the file, so an idle pi of the chat is not disturbed.
func (m *Manager) Fork(ctx context.Context, botID, chatID, entryID string) (*Branch, error) {
	bot, err := m.bots.Get(botID)
	if err != nil {
		return nil, err
	}
	if m.Temporary(botID, chatID) != nil {
		return nil, ErrTemporary // a branch would be a kept copy
	}
	sess, err := m.sessions.Read(botID, chatID)
	if err != nil {
		return nil, err
	}
	at, err := forkPoint(sess, entryID)
	if err != nil {
		return nil, err
	}
	if m.busy(chatID) {
		return nil, errBusy
	}
	msg := sess.Entries[at].Message
	br := &Branch{Text: sessions.Text(msg), Attachments: sessions.Attachments(msg)}
	if br.Attachments == nil {
		br.Attachments = []sessions.Attachment{}
	}
	name := branchName(sess)
	if answered(sess.Entries[:at]) {
		id, err := m.forkFile(ctx, bot, sess, entryID, name)
		if err != nil {
			return nil, err
		}
		if forked, err := m.sessions.Read(botID, id); err == nil {
			br.Chat = forked.Info
			return br, nil
		}
		// pi made a session and wrote no file for it: go on as below.
	}
	br.Chat = m.draftBranch(botID, name, sess.Model)
	return br, nil
}

// forkPoint finds the entry a fork is asked at. Only a user message can
// be one: the branch ends before it and the user writes it anew.
func forkPoint(sess *sessions.Session, entryID string) (int, error) {
	for i, e := range sess.Entries {
		if e.ID != entryID {
			continue
		}
		if e.Type != "message" || sessions.Role(e.Message) != "user" {
			return 0, fmt.Errorf("%w: a chat is branched at one of your own messages", errInvalid)
		}
		return i, nil
	}
	return 0, fmt.Errorf("this message is not in the chat: %w", sessions.ErrNotFound)
}

// busy reports whether the chat has a run or a compaction in flight.
// The session file is in the middle of being written then.
func (m *Manager) busy(chatID string) bool {
	m.mu.Lock()
	c := m.chats[chatID]
	m.mu.Unlock()
	if c == nil {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.running || c.compacting
}

// answered reports whether an assistant message is among the entries.
// pi writes a session file with the first answer and not before, so a
// branch whose history holds none has no file: forking at a chat's
// first message gives a chat that does not exist yet.
func answered(entries []sessions.Entry) bool {
	for _, e := range entries {
		if e.Type == "message" && sessions.Role(e.Message) == "assistant" {
			return true
		}
	}
	return false
}

// branchName names a branch after its origin.
func branchName(sess *sessions.Session) string {
	name := sess.Name
	if name == "" {
		name = Title(sess.Preview)
	}
	m := branchRE.FindStringSubmatch(name)
	if m == nil {
		return name + " (branch)"
	}
	// A branch of a branch counts up, "X (branch 2)", instead of
	// repeating the mark or leaving two chats with one name.
	n := 1
	if m[1] != "" {
		n, _ = strconv.Atoi(m[1])
	}
	return fmt.Sprintf("%s (branch %d)", strings.TrimSuffix(name, m[0]), n+1)
}

// draftBranch makes a chat without a file, as Create does, that will
// take the branch's name and its origin's model with its first message.
func (m *Manager) draftBranch(botID, name, model string) sessions.Info {
	c := m.get(botID, bots.NewID(), true)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.presetName = name
	if validModel(model) {
		c.presetModel = model
	}
	return sessions.Info{ID: c.ID, Name: name, Created: c.created, Modified: c.created, Model: c.presetModel}
}

// forkWait is how long the helper pi gets to leave after its input was
// closed. It writes the new file's last entry (the name) on its way out.
var forkWait = 15 * time.Second

// forkFile runs pi's fork on a helper process and returns the id of the
// session it made.
func (m *Manager) forkFile(ctx context.Context, bot *bots.Bot, sess *sessions.Session, entryID, name string) (string, error) {
	sp := m.profileSpawn(bot)
	sp.SessionFile = sess.File
	// The session's own model and thinking level, so that starting the
	// helper is no change pi would record in the origin's file.
	if validModel(sess.Model) {
		sp.Model = sess.Model
	}
	if sess.Thinking != "" {
		sp.Thinking = sess.Thinking
	}
	proc, err := m.spawner.Spawn(sp)
	if err != nil {
		return "", err
	}
	rpc := pirpc.New(proc, proc, func(*pirpc.Record) {})
	defer func() {
		_ = proc.Close()
		select {
		case <-rpc.Done():
		case <-time.After(forkWait):
		}
		_ = proc.Kill()
	}()
	return forkOn(ctx, rpc, sess.ID, entryID, name)
}

// forkOn sends the commands: fork, ask which session that made, name it.
func forkOn(ctx context.Context, rpc *pirpc.Client, origin, entryID, name string) (string, error) {
	cancelled, err := rpc.Fork(ctx, entryID)
	if err != nil {
		return "", err
	}
	if cancelled {
		return "", errors.New("the branch was refused by an extension")
	}
	state, err := rpc.GetState(ctx)
	if err != nil {
		return "", err
	}
	// What pi says is checked like everything from the agent container:
	// the id becomes a file name to look for.
	if !sessions.ValidID(state.SessionID) || state.SessionID == origin {
		return "", errors.New("the assistant did not make a branch")
	}
	if err := rpc.SetSessionName(ctx, name); err != nil {
		return "", err
	}
	return state.SessionID, nil
}
