package tui

import (
	"context"
	"errors"
	"slices"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"git.buetow.org/assistants/internal/bots"
	"git.buetow.org/assistants/internal/client"
	"git.buetow.org/assistants/internal/direct"
)

// The turns of Direct mode (directmode.go): asking the model, and showing
// its answer through the same transcript as the server's.

// sendDirect puts a message on screen and asks the model, after the
// answer that is being written.
func (m *Model) sendDirect(text string, files []Attachment) tea.Cmd {
	id := newClientID()
	m.tr.AddLocalUser(id, text, files)
	if len(files) > 0 { // a message of before, sent again with r
		m.tr.FailSend(id, "Direct mode sends text only.")
		m.refreshView(true)
		return nil
	}
	m.shellNote = shellDone{} // this message follows it
	m.queueDirect(id)
	cmd := m.nextDirect()
	m.refreshView(true)
	return cmd
}

func (m *Model) queueDirect(id string) {
	m.direct.waiting = append(m.direct.waiting, id)
	if m.direct.cancel != nil {
		m.tr.Ack(id, "queued")
		m.tr.MarkFollowUp(id) // it waits for the whole answer
	}
}

// nextDirect asks the oldest waiting question.
func (m *Model) nextDirect() tea.Cmd {
	d := &m.direct
	if d.cancel != nil || len(d.waiting) == 0 {
		return nil
	}
	d.client, d.waiting = d.waiting[0], d.waiting[1:]
	it := m.tr.local(d.client)
	if it == nil {
		return m.nextDirect()
	}
	m.tr.deliver(d.client)
	ctx, cancel := context.WithCancel(context.Background())
	d.cancel = cancel
	d.asking = client.Exchange{ID: bots.NewID(), Prompt: it.Text, Model: m.opts.Direct.Model, Sent: m.now().UTC()}
	m.setRunning(true, "")
	m.phase = textThinking
	r := direct.Request{Model: m.opts.Direct.Model, Web: m.directWeb(), History: d.thread.Exchanges(), Prompt: it.Text}
	if b := m.bot(); b != nil {
		r.Persona = b.Persona
	}
	if m.laptop.files != nil {
		r.Local = &direct.Local{Files: m.laptop.files, Activity: func(string) {}}
	}
	return tea.Batch(m.askDirect(ctx, r), m.startTicker())
}

// askDirect runs the request in the background and hands out the answer
// piece by piece, as the stream's reader does.
func (m *Model) askDirect(ctx context.Context, r direct.Request) tea.Cmd {
	opts, session := m.opts.Direct, m.direct.session
	complete := opts.Complete
	if complete == nil {
		complete = direct.Complete
	}
	pieces := make(chan directPiece, 64)
	go func() {
		defer close(pieces)
		key, err := opts.Key()
		if err == nil {
			r.Key = key
			err = complete(ctx, r, func(s string) { pieces <- directPiece{session: session, text: s, pieces: pieces} })
		}
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		pieces <- directPiece{session: session, done: true, err: r.Local.Explain(err), pieces: pieces}
	}()
	m.direct.pieces = pieces
	return nextPiece(pieces)
}

func nextPiece(pieces <-chan directPiece) tea.Cmd {
	return func() tea.Msg {
		p, ok := <-pieces
		if !ok {
			return nil
		}
		return p
	}
}

func (m *Model) onDirectPiece(p directPiece) tea.Cmd {
	if p.session != m.direct.session {
		// Nobody waits for this answer any more. Read on, or the request
		// would block for ever on a full channel.
		return nextPiece(p.pieces)
	}
	if !p.done {
		m.phase = ""
		m.direct.asking.Answer += p.text
		ev := Event{Type: "message_update"}
		ev.AME.Type, ev.AME.Delta = "text_delta", p.text
		m.tr.Apply(ev)
		m.refreshView(false)
		return nextPiece(p.pieces)
	}
	cmd := m.endDirectTurn(p.err)
	m.refreshView(false)
	return cmd
}

// endDirectTurn keeps the turn, or says why there is none.
func (m *Model) endDirectTurn(err error) tea.Cmd {
	d := &m.direct
	d.cancel()
	d.cancel = nil
	stopped := errors.Is(err, context.Canceled)
	answer := d.asking.Answer
	var cmds []tea.Cmd
	if keep := err == nil || stopped || errors.Is(err, direct.ErrCut); keep && strings.TrimSpace(answer) != "" {
		cmds = append(cmds, m.keepDirectTurn())
		if err != nil && !stopped {
			cmds = append(cmds, m.setNotify(err.Error(), 2*noticeTime))
		}
		m.tr.settle(stopped)
	} else {
		why := "Stopped."
		if !stopped && err != nil {
			why = err.Error()
		}
		m.tr.dropAnswer()
		m.tr.settle(false)
		m.tr.failDelivered(d.client, why) // r asks again
	}
	m.setRunning(false, "")
	if stopped {
		m.restoreToDirectBox()
	}
	if !stopped && err == nil {
		cmds = append(cmds, m.speakNewAnswer(false))
	}
	if d.back && len(d.waiting) == 0 {
		return tea.Batch(append(cmds, m.syncDirect())...)
	}
	return tea.Batch(append(cmds, m.nextDirect())...)
}

// Stop returns only Direct's waiting messages. Those typed offline can
// still say Sending, and a Queued message can belong to the server.
func (m *Model) restoreToDirectBox() {
	var texts []string
	for _, id := range m.direct.waiting {
		if it := m.tr.local(id); it != nil {
			texts = append(texts, it.Text)
			m.tr.RemoveLocal(id)
		}
	}
	m.direct.waiting = nil
	if len(texts) > 0 {
		m.restoreToComposer(texts, nil)
	}
}

func (m *Model) keepDirectTurn() tea.Cmd {
	d := &m.direct
	d.asking.Finished = m.now().UTC()
	d.thread.Turns = append(d.thread.Turns, d.asking)
	if err := m.opts.Direct.Store.Save(d.thread); err != nil {
		return m.setNotify("This turn is only in memory until the server is back: "+err.Error(), 2*noticeTime)
	}
	return nil
}

// exchangesOf pairs what is on screen: the context for the model. The
// words of a tool are left out, and so is a question without an answer.
func exchangesOf(items []Item) []client.Exchange {
	var list []client.Exchange
	var x client.Exchange
	flush := func() {
		if x.Prompt != "" && x.Answer != "" {
			list = append(list, x)
		}
		x = client.Exchange{}
	}
	for _, it := range items {
		switch {
		case it.Kind == KindUser && delivered(it):
			flush()
			x.Prompt = it.Text
		case it.Kind == KindAssistant && strings.TrimSpace(it.Text) != "":
			// The last text of a run with tools is the answer; those
			// before it say what the bot was about to do.
			x.Answer = it.Text
		}
	}
	flush()
	return list
}

// What Direct mode does to the transcript.

// addExchange shows a turn this machine remembers.
func (t *Transcript) addExchange(x client.Exchange) {
	t.Items = append(t.Items,
		Item{Kind: KindUser, Text: client.Printable(x.Prompt), Done: true, echoed: true},
		Item{Kind: KindAssistant, Text: client.Printable(x.Answer), Done: true})
}

// deliver marks a message as read. Reset keeps messages the server has
// not echoed, to send them again: these must not be among them.
func (t *Transcript) deliver(clientID string) {
	if it := t.local(clientID); it != nil {
		it.State, it.Done, it.echoed = Sent, true, true
		t.moveToEnd(t.indexOf(clientID)) // a queued one comes after the answer before it
	}
}

// failDelivered marks a message as not sent although the model was asked.
// It counts as undelivered again: nobody else has it, so Reset must keep
// it when the server's history comes back.
func (t *Transcript) failDelivered(clientID, why string) {
	t.FailSend(clientID, why)
	if it := t.local(clientID); it != nil {
		it.echoed = false
	}
}

func (t *Transcript) indexOf(clientID string) int {
	for i := range t.Items {
		if t.Items[i].ClientID == clientID && clientID != "" {
			return i
		}
	}
	return len(t.Items)
}

// noticeBefore draws a notice above the first of the messages with these
// ids, or at the end.
func (t *Transcript) noticeBefore(key, text string, ids []string) {
	t.dropNotice(key)
	at := len(t.Items)
	for _, id := range ids {
		at = min(at, t.indexOf(id))
	}
	n := Item{Kind: KindNotice, Key: key, Text: client.Printable(text), Done: true}
	t.Items = append(t.Items[:at], append([]Item{n}, t.Items[at:]...)...)
	t.cur = -1
}

// dropAnswer removes the beginning of an answer that failed: its question
// is asked again as a whole.
func (t *Transcript) dropAnswer() {
	t.Items = slices.DeleteFunc(t.Items, func(it Item) bool { return it.Kind == KindAssistant && !it.Done })
	t.cur = -1
}
