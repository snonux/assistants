package tui

import (
	"strings"
	"time"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"

	"git.buetow.org/assistants/internal/client"
)

// onRecord handles one record of the stream and asks for the next.
func (m *Model) onRecord(msg recMsg) tea.Cmd {
	if msg.gen != m.gen {
		return nil
	}
	if msg.rec != nil && msg.rec.Type == "closed" {
		return m.onClosed(msg.rec)
	}
	if msg.err != nil {
		return m.connLost(msg.err)
	}
	cmds := []tea.Cmd{m.handleRecord(msg.rec)}
	if m.conn != nil && m.gen == msg.gen {
		cmds = append(cmds, m.readCmd())
	}
	m.refreshView(false)
	return tea.Batch(cmds...)
}

// onClosed handles the server ending the stream: a deleted chat is
// final, and so is a temporary chat that ended (deleted, expired,
// lost: its message is shown and nothing reconnects); a lagging client
// reconnects at once and resumes.
func (m *Model) onClosed(rec *client.Record) tea.Cmd {
	reason := rec.Reason
	if m.temp != nil && reason != "lagging" {
		if m.deleting != "" && m.deleting == m.chatID {
			m.closeConn() // this client's own /end or /clear: the request goes on
			return nil
		}
		return m.tempEnded(rec.Message)
	}
	if reason == "deleted" {
		if m.deleting != "" && m.deleting == m.chatID {
			// This client's own /clear or Ctrl-D: the server closes the
			// stream before it answers the request. What follows (the
			// draft, the undo hint) is the request's business.
			m.closeConn()
			return nil
		}
		return m.chatGone(textChatDeleted)
	}
	m.attempt = 0
	return m.connLost(errClosed)
}

type closedError struct{}

func (closedError) Error() string { return "stream closed" }

var errClosed error = closedError{}

func (m *Model) handleRecord(rec *client.Record) tea.Cmd {
	switch rec.Type {
	case "local_call":
		return m.laptopCall(rec)
	case "history":
		return m.onHistory(rec)
	case "resumed":
		return m.onResumed(rec)
	case "ack":
		if rec.ClientID == m.laptop.prompt && rec.Disposition != "started" {
			m.resetLaptopRun()
		}
		m.tr.Ack(rec.ClientID, rec.Disposition)
		delete(m.outbox, rec.ClientID)
		if !m.running && m.phase == textSending && (rec.Disposition == "builtin" || rec.Disposition == "handled") {
			m.phase = "" // a command: no run follows
		}
		return nil
	case "error":
		return m.onNoticeError(rec)
	case "":
		return m.onSeqEvent(rec)
	}
	return nil
}

// opened is the common part of both opening records.
func (m *Model) opened(rec *client.Record) {
	m.reconnecting, m.attempt = false, 0
	m.direct.declined = false // the next outage is another one
	m.laptop.supported = rec.LocalTools
	m.epoch, m.runID = rec.Epoch, rec.RunStarted
	m.setRunning(rec.Running, rec.RunStarted)
	if !rec.Running {
		m.starting = false // announced before the outage, and never begun
	}
	if rec.Model != "" {
		m.chatModel = rec.Model
	}
	if rec.Chat.Thinking != "" {
		// The level chosen in this chat earlier: the status line shows it
		// after a restart too, as the web UI's head does.
		m.thinking = rec.Chat.Thinking
	}
	m.adoptTemp(rec.Chat)
	if m.dlg != nil && (rec.Type == "history" || !rec.Running) {
		// The question may have been answered elsewhere while this screen
		// was away. One that still waits is asked again by the replay.
		m.dlg, m.mode = nil, modeChat
	}
}

// reopened draws the client's own lines once the opening has settled
// what the transcript is.
func (m *Model) reopened() {
	if n := len(m.tr.Items); n > 0 && m.tr.Items[n-1].Kind == KindNotice && m.tr.Items[n-1].Text == m.shellNote.text {
		m.shellNote = shellDone{} // the history that was just loaded ends with it
	}
	m.drawShell()
	if strings.HasSuffix(m.shellNote.text, textShellLeft) || strings.HasSuffix(m.shellNote.text, textShellNotRun) {
		m.shellNote = shellDone{} // about the chat before this one: once is enough
	}
	m.noteLostWorkspace()
	m.rememberChat()
}

// onHistory replaces the transcript: a fresh open, or a reconnect to a
// restarted server (a new epoch). The events of a run in flight follow
// from their first one, so the event counter starts again.
func (m *Model) onHistory(rec *client.Record) tea.Cmd {
	laptop := m.laptop.prompt // before opened: a run that is over forgets it
	if rec.RunStarted != m.runID {
		m.abortWanted = false // another run: Stop was not meant for it
	}
	m.opened(rec)
	// The opening's seq is the newest event, not where this screen
	// stands. With a run in flight its events are replayed from the
	// first one, so we start at 0; with none, nothing follows and the
	// seq is the position.
	m.lastEv = 0
	if !rec.Running {
		m.lastEv = rec.LastSeq
	}
	m.tr.Reset(rec.Entries, rec.ClientIDs)
	if it := m.tr.local(laptop); laptop != "" && it != nil && it.State == Sending && rec.ClientIDs {
		// Its permission was for the connection that is gone. Sent again
		// by itself it would run without the files it is about.
		m.tr.FailSend(laptop, textSendFailed)
		delete(m.outbox, laptop)
	}
	m.tr.Running = rec.Running
	m.reopened()
	if rec.Chat.ForkedFrom != "" {
		m.forkedFrom = rec.Chat.ForkedFrom
	}
	m.scheduledBy, m.scheduledTitle = rec.Chat.ScheduledBy, client.Printable(rec.Chat.ScheduledTitle)
	note := m.setScheduleNote() // under the branch note, should a chat ever have both
	m.setBranchNote()
	var seen tea.Cmd
	if rec.Chat.Unread {
		seen = m.markRead() // its newest answer is on screen now
	}
	// A question asked before this screen was here: the events of the
	// run replay it, and the list route has it when they do not.
	return tea.Batch(m.catchUpDirect(), m.sendWaitingShell(), m.flushOutbox(), m.sendWantedAbort(rec.Running), seen, note, m.loadConfirms(m.botID, m.chatID))
}

// onResumed keeps what the screen has: the events after lastEv follow.
func (m *Model) onResumed(rec *client.Record) tea.Cmd {
	m.opened(rec)
	if !rec.Running {
		m.lastEv = max(m.lastEv, rec.LastSeq)
	}
	m.tr.Running = rec.Running
	m.reopened()
	return tea.Batch(m.catchUpDirect(), m.flushOutbox(), m.sendWantedAbort(rec.Running))
}

// sendWantedAbort sends the Stop the user asked for while disconnected,
// if the run is still going; a run that ended meanwhile needs none.
func (m *Model) sendWantedAbort(running bool) tea.Cmd {
	wanted := m.abortWanted
	if !running {
		m.abortWanted = false
	}
	if !wanted || !running || m.conn == nil {
		return nil
	}
	conn := m.conn
	return tea.Batch(func() tea.Msg { return sentMsg{err: conn.Abort()} }, m.setNotify("stopping…", 3*time.Second))
}

// flushOutbox sends the prompts nobody has acknowledged yet. The server
// answers a repeated client id with an ack and does not run it twice,
// so this is safe after a reconnect.
func (m *Model) flushOutbox() tea.Cmd {
	var cmds []tea.Cmd
	for _, it := range m.tr.Outstanding() {
		out, ok := m.outbox[it.ClientID]
		if !ok { // acknowledged once, and not in the history: see Reset
			out = outgoing{text: it.Text, followUp: it.FollowUp}
			for _, a := range it.Attachments {
				out.atts = append(out.atts, a.ID)
			}
			m.outbox[it.ClientID] = out
		}
		cmds = append(cmds, m.sendPrompt(it.ClientID, out))
	}
	return tea.Batch(cmds...)
}

func (m *Model) sendPrompt(clientID string, out outgoing) tea.Cmd {
	conn := m.conn
	if conn == nil {
		return nil
	}
	if c, ok := conn.(*client.Stream); ok && out.files != nil {
		// A fast branch approval can beat the opening record. Its history
		// handler flushes this prompt once we know the server capability.
		if m.epoch == "" {
			return nil
		}
		m.markSent(clientID)
		return m.sendLaptop(c, clientID, out)
	}
	m.markSent(clientID)
	return func() tea.Msg {
		_, err := conn.PromptAs(clientID, out.text, out.atts, out.followUp)
		return sentMsg{err: err}
	}
}

// onNoticeError is the server's answer to a command of ours that
// failed (an error notice carrying a client id), or some other error.
func (m *Model) onNoticeError(rec *client.Record) tea.Cmd {
	if rec.ClientID != "" && rec.ClientID == m.laptop.prompt {
		m.resetLaptopRun()
	}
	if !m.running {
		m.phase = ""
	}
	if rec.ClientID == "" {
		return m.setNotify(first(rec.Message, textCmdFailed), 8*time.Second)
	}
	out, hadOut := m.outbox[rec.ClientID]
	delete(m.outbox, rec.ClientID)
	if rec.Code == "stopped" {
		// Stopped before delivery: as if it had not been sent yet. The
		// bubble goes and the words are back in the composer.
		var files []Attachment
		if it := m.tr.local(rec.ClientID); it != nil {
			files = it.Attachments
		}
		m.tr.RemoveLocal(rec.ClientID)
		if hadOut {
			m.restoreToComposer([]string{out.text}, files)
		}
		return nil
	}
	// Anything else: the bubble stays with the reason, and r sends it
	// again. The text is on screen either way, never lost.
	m.tr.FailSend(rec.ClientID, first(rec.Message, textSendFailed))
	return nil
}

// onSeqEvent handles {"seq":N,"event":{…}}. Events at or below the last
// one seen are dropped: a resumed stream may repeat the edge.
func (m *Model) onSeqEvent(rec *client.Record) tea.Cmd {
	if rec.Seq <= m.lastEv {
		return nil
	}
	m.lastEv = rec.Seq
	ev := DecodeEventSafe(rec.Event)
	if cmd, ours := m.confirmEvent(ev.Type, rec.Event); ours {
		return cmd // the browser's question, or its end: the card's business
	}
	if ev.Type == "run_chat" && ev.Chat != "" {
		// The missed run approved here has begun: its work is in a chat
		// of its own, and that is what one wants to see now.
		return m.openChat(m.botID, ev.Chat)
	}
	return m.onEvent(ev)
}

// onEvent applies one event to the transcript and to the screen state.
func (m *Model) onEvent(ev Event) tea.Cmd {
	var cmds []tea.Cmd
	switch ev.Type {
	case "starting":
		if !m.starting && !m.running {
			m.runStarted = m.now() // the clock of "Waking up…" starts now
		}
		m.starting, m.phase = true, textWaking
		cmds = append(cmds, m.startTicker())
	case "user_shell":
		if ev.ClientID != "" && (ev.ClientID == m.shell.id || ev.ClientID == m.shellNote.id) {
			return nil // this window's own command: drawShell has its line
		}
		if !m.running {
			m.starting, m.phase = false, "" // pi was started for this alone
		}
	case "agent_start":
		m.starting, m.fatal, m.phase = false, "", textThinking
		if !m.running {
			m.setRunning(true, "")
			cmds = append(cmds, m.startTicker())
		}
	case "agent_settled":
		m.starting = false
		m.setRunning(false, "")
		// The answer arrived under the user's eyes: it is read.
		cmds = append(cmds, m.loadChats(m.botID), m.loadBots(false), m.markRead())
	case "model_changed":
		m.chatModel = ev.Model // the status line shows it; the conversation gets no line for it
	case "expires":
		if m.temp != nil && ev.Expires != nil {
			m.temp.expires = *ev.Expires // the banner counts down to it
		}
	case "thinking_changed":
		m.thinking = ev.Thinking // the transcript adds the quiet note
	case "message_update", "tool_execution_start", "tool_execution_end", "compaction_start", "compaction_end", "auto_retry_start", "auto_retry_end":
		m.phase = m.phaseAfter(ev)
	case "dialog_closed":
		if m.dlg != nil && m.dlg.id == ev.ID {
			m.dlg, m.mode = nil, modeChat
		}
	case "error":
		cmds = append(cmds, m.onFatal(ev))
	case "extension_ui_request":
		cmds = append(cmds, m.onExtensionUI(ev))
	case "session_info_changed":
		cmds = append(cmds, m.loadChats(m.botID))
	}
	res := m.tr.Apply(ev)
	if res.Settled {
		m.rememberChat()                                  // after Apply: with the answer that just ended
		cmds = append(cmds, m.speakNewAnswer(ev.Aborted)) // /speak on; after Apply, which completed the answer
	}
	if len(res.Restored)+len(res.RestoredFiles) > 0 {
		m.restoreToComposer(res.Restored, res.RestoredFiles)
	}
	return tea.Batch(cmds...)
}

func (m *Model) setRunning(running bool, since string) {
	m.running = running
	m.tr.Running = running
	if !running {
		m.abortWanted = false // the run it was meant for is over
		m.resetLaptopRun()
		m.phase = ""
		return
	}
	m.runStarted = m.now()
	if t, err := time.Parse(time.RFC3339Nano, since); err == nil && since != "" {
		m.runStarted = t
	}
}

// restoreToComposer puts stopped, queued messages back for editing. Their
// files are on the server already and return by their upload ids.
func (m *Model) restoreToComposer(texts []string, files []Attachment) {
	// During an edit the box belongs to the branch. Restore the queue
	// to the original chat's draft, which endEdit will put back.
	atts := &m.atts
	if m.editing != nil {
		atts = &m.editing.atts
	}
	for _, a := range files {
		*atts = append(*atts, &attachment{name: a.Name, id: a.ID, kind: a.Kind, state: attReady, scope: m.tempScope()})
	}
	joined := strings.Join(texts, "\n")
	if joined == "" {
		m.layout()
		return
	}
	if cur := m.draftText(); cur != "" {
		joined = cur + "\n" + joined
	}
	if m.editing != nil {
		m.editing.draft = joined
	} else {
		m.setComposer(joined)
	}
	m.layout()
}

// onFatal shows an error event quietly: one line in the transcript and
// the retry hint in the status line.
func (m *Model) onFatal(ev Event) tea.Cmd {
	text := ev.MessageText()
	if text == "" {
		text = ev.Code
	}
	if !ev.Fatal {
		return m.setNotify(text, 8*time.Second)
	}
	m.fatal = text
	m.starting = false
	m.setRunning(false, "")
	m.tr.FailTaken(first(text, textProcessDied))
	if text == "" {
		m.tr.Notice("fatal", textProcessDied)
	} else {
		m.tr.Notice("fatal", "The assistant stopped: "+text)
	}
	return nil
}

// phaseAfter is what the bot is doing once ev has happened, in the web
// UI's words (web/src/stream.ts): the status line's answer to "why is
// nothing appearing".
func (m *Model) phaseAfter(ev Event) string {
	switch ev.Type {
	case "message_update":
		switch ev.AME.Type {
		case "text_delta":
			return "" // the answer is being written: the text says enough
		case "thinking_delta":
			return textThinking
		case "toolcall_start":
			m.drafting = toolDraft{tool: ev.AME.ToolName}
			return m.drafting.phase()
		case "toolcall_delta":
			m.drafting.chars += utf8.RuneCountInString(ev.AME.Delta)
			return m.drafting.phase()
		}
		return m.phase
	case "tool_execution_start":
		if strings.HasPrefix(ev.ToolName, "local_") {
			return ToolLabel(ev.ToolName, ev.Args)
		}
		return ToolPhase(ev.ToolName)
	case "compaction_start":
		return textSummarising
	case "compaction_end":
		return ""
	case "auto_retry_start":
		if m.tr != nil && m.tr.HasBudgetError() {
			return ""
		}
		return textProviderBusy(max(1, ev.Attempt), orInt(ev.MaxAttempts, 3), (ev.DelayMs+500)/1000)
	}
	if m.running {
		return textThinking // a tool or a retry is over: the model goes on
	}
	return ""
}

// toolDraft is a tool call while the model still writes its arguments.
// Those of a report are thousands of characters and take minutes with a
// slow model, and nothing else is heard from it in that time.
type toolDraft struct {
	tool  string
	chars int
}

// draftShown is the length from which a call's size is said: a query or
// an address is written in a blink.
const draftShown = 300

// phase is the status line meanwhile: "Writing… 4200 characters". The
// count goes by the hundred, to be read and not to flicker.
func (d toolDraft) phase() string {
	if d.chars < draftShown {
		return ToolPhase(d.tool)
	}
	return ToolPhase(d.tool) + " " + itoa(d.chars/100*100) + " characters"
}

func orInt(n, def int) int {
	if n == 0 {
		return def
	}
	return n
}
