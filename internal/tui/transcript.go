package tui

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"git.buetow.org/assistants/internal/client"
	"git.buetow.org/assistants/internal/sessions"
)

// ItemKind is what a transcript item is.
type ItemKind int

// The kinds of transcript items.
const (
	KindUser ItemKind = iota
	KindAssistant
	KindTool
	KindNotice // a line of the client's own: "compacted", an error
)

// SendState is where a message typed in this client stands. Messages
// that came from history or from another client have SendNone.
type SendState int

// The states of a sent message: sending until the server's ack, then
// sent (a run began), queued (behind a run in flight), or failed.
const (
	SendNone SendState = iota
	Sending
	Sent
	Queued
	Failed
)

// Attachment is a file sent with a user message.
type Attachment = sessions.Attachment

// Item is one thing in the transcript. History entries and live events
// both become Items through the same Transcript, so a reloaded chat
// looks like the one that was streamed.
type Item struct {
	Kind ItemKind
	Key  string // entry id, tool call id, client id or notice key
	Text string
	Done bool // the message is complete (assistant) or the echo has arrived (user)

	// user
	Attachments []Attachment
	ClientID    string // set for messages typed here
	remoteID    string // other senders' prompt ids must stay out of the outbox
	echoOrder   int    // local messages can be displayed before earlier echoes
	State       SendState
	FailMsg     string
	// FollowUp: sent to wait for the end of the run in flight instead of
	// steering it; kept so a resend goes the same way.
	FollowUp bool
	echoed   bool
	open     bool // between message_start and message_end of an echo
	editing  bool // a live message from another client has no key to identify it by
	// dupOfHistory marks a kept, unacknowledged message whose text the
	// reloaded history shows too; see Reset.
	dupOfHistory bool
	command      bool // the server ran it as a command: no echo comes

	// assistant
	Thinking string
	Err      string // the model's error, when the answer ended in one
	Stopped  bool   // the user stopped the run during this answer
	// Who answered (pi's provider and model id) and the server's
	// figures of this message, one request to the model.
	Provider, Model string
	Stats           *sessions.Stats

	// tool
	ToolName string
	Args     json.RawMessage
	Label    string
	Output   string
	IsError  bool
	Finished bool
	// Started and Took time a call that this client watched; a call
	// from the history has neither (the session file keeps no times).
	Started time.Time
	Took    time.Duration
	// Images are the pictures the call made (the result's
	// details.images): files in the agent's home, for /open and /save.
	Images []ToolImage
	// Files are the files the call wrote for the person (the result's
	// details.files): shown as chips under the answer, for /view.
	Files []ToolFile
}

// Transcript reduces history entries and stream events to Items.
type Transcript struct {
	Items   []Item
	Running bool // between agent_start and agent_settled
	cur     int  // index of the assistant item being streamed, or -1
	echoes  int  // user messages since the last history
	// Context is the chat's context size in tokens: that of the newest
	// answer. 0: not known, as before the first answer and after a
	// compaction (it shrinks the context by an amount nobody reports).
	Context int64
	// Now is the clock for tool durations; nil means time.Now.
	Now func() time.Time
}

func (t *Transcript) now() time.Time {
	if t.Now != nil {
		return t.Now()
	}
	return time.Now()
}

// NewTranscript returns an empty transcript.
func NewTranscript() *Transcript { return &Transcript{cur: -1} }

// HasBudgetError says whether the chat shows the server's daily cap:
// then pi's automatic retry is not a provider being busy.
func (t *Transcript) HasBudgetError() bool {
	err := t.lastAssistantError()
	return err == textBudgetUsed || err == textSpendingLimit
}

// lastAssistantError is the error of the newest assistant item, "" if
// the last item is a user's or there is none.
func (t *Transcript) lastAssistantError() string {
	for i := len(t.Items) - 1; i >= 0; i-- {
		switch t.Items[i].Kind {
		case KindAssistant:
			return t.Items[i].Err
		case KindUser:
			return ""
		}
	}
	return ""
}

// lastIsBudgetError reports the newest item is a budget refusal: pi
// retries it, but the user should see one sentence, not one per try.
func (t *Transcript) lastIsBudgetError() bool {
	if len(t.Items) == 0 {
		return false
	}
	it := t.Items[len(t.Items)-1]
	return it.Kind == KindAssistant && (it.Err == textBudgetUsed || it.Err == textSpendingLimit)
}

// isBudgetError is a settled assistant refusal after parseMessage has
// turned the proxy's 429 into the one sentence the clients show.
func isBudgetError(m message) bool {
	return m.StopReason == "error" && (m.ErrorMessage == textBudgetUsed || m.ErrorMessage == textSpendingLimit)
}

// message is the part of a pi message the reducer reads.
type message struct {
	Role         string          `json:"role"`
	Provider     string          `json:"provider"`
	Model        string          `json:"model"`
	Stats        *sessions.Stats `json:"stats"`
	Content      json.RawMessage `json:"content"`
	Attachments  []Attachment    `json:"attachments"`
	StopReason   string          `json:"stopReason"`
	ErrorMessage string          `json:"errorMessage"`
	ToolCallID   string          `json:"toolCallId"`
	ToolName     string          `json:"toolName"`
	IsError      bool            `json:"isError"`
	Command      string          `json:"command"` // bashExecution
	Output       string          `json:"output"`
	ExitCode     *int            `json:"exitCode"`
	Cancelled    bool            `json:"cancelled"`
	Truncated    bool            `json:"truncated"`
	// raw is the message as it came: a tool result's details are read
	// from it (pictures.go).
	raw json.RawMessage
}

// block is one element of an assistant message's content array.
type block struct {
	Type      string          `json:"type"`
	Text      string          `json:"text"`
	Thinking  string          `json:"thinking"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
}

// parseMessage decodes a message and makes its strings printable: model
// and tool text may carry terminal escape sequences (see client.Printable).
func parseMessage(raw json.RawMessage) message {
	var m message
	_ = json.Unmarshal(raw, &m)
	m.raw = raw
	if b := budgetErrorText(client.Printable(m.ErrorMessage)); b != "" {
		m.ErrorMessage = b
	} else {
		m.ErrorMessage = client.Printable(m.ErrorMessage)
	}
	m.Provider, m.Model = client.Printable(m.Provider), client.Printable(m.Model)
	m.ToolName = client.Printable(m.ToolName)
	m.Command = client.Printable(m.Command)
	m.Output = client.Printable(m.Output)
	for i := range m.Attachments {
		m.Attachments[i].Name = client.Printable(m.Attachments[i].Name)
	}
	return m
}

func (m message) blocks() []block {
	var bs []block
	_ = json.Unmarshal(m.Content, &bs)
	return bs
}

// text returns the answer text and the thinking text of a message.
func (m message) text() (text, thinking string) {
	var s string
	if json.Unmarshal(m.Content, &s) == nil {
		return client.Printable(s), ""
	}
	var t, th []string
	for _, b := range m.blocks() {
		switch b.Type {
		case "text":
			t = append(t, b.Text)
		case "thinking":
			th = append(th, b.Thinking)
		}
	}
	return client.Printable(strings.Join(t, "\n")), client.Printable(strings.Join(th, "\n"))
}

// Reset empties the transcript for a new history. Messages of this
// client that the server has not acknowledged survive and are sent
// again: guessing from the text whether the history already holds them
// would drop a new message that repeats an old one ("continue"). If the
// text does occur among the recent user messages, the kept item is
// marked, and its ack removes it when no run is in flight (the server
// had taken the message before the link dropped).
//
// byID: the entries name the senders of the user messages. Then nothing
// is guessed: a message of this client is in the history, or the
// assistant has not read it, whatever its ack said ("queued" in a server
// that was restarted since), and it is sent again.
func (t *Transcript) Reset(entries []sessions.Entry, byID bool) {
	shown := map[string]bool{}
	for _, e := range entries {
		shown[e.ClientID] = byID && e.ClientID != ""
	}
	var keep []Item
	for _, it := range t.Items {
		if it.Kind != KindUser || it.ClientID == "" || it.echoed || shown[it.ClientID] {
			continue
		}
		if byID && it.State != Failed && !it.command {
			it.State = Sending
		}
		keep = append(keep, it)
	}
	*t = Transcript{cur: -1, Now: t.Now}
	t.LoadEntries(entries)
	for _, it := range keep {
		it.dupOfHistory = !byID && it.State != Failed && t.recentUser(it.Text)
		t.Items = append(t.Items, it)
	}
}

// recentUser reports whether one of the last few user items has text.
func (t *Transcript) recentUser(text string) bool {
	seen := 0
	for i := len(t.Items) - 1; i >= 0 && seen < 6; i-- {
		seen++
		if t.Items[i].Kind == KindUser && strings.TrimSpace(t.Items[i].Text) == strings.TrimSpace(text) {
			return true
		}
	}
	return false
}

// LoadEntries appends settled history entries.
func (t *Transcript) LoadEntries(entries []sessions.Entry) {
	for _, e := range entries {
		switch e.Type {
		case "compaction":
			t.notice("compaction-"+e.ID, textCompacted)
			t.Context = 0
		case "custom_message":
			if text := client.Printable(sessions.Text(e.Message)); text != "" {
				t.notice("custom-"+e.ID, text)
			}
		case "message":
			t.loadMessage(e.ID, parseMessage(e.Message))
		}
	}
}

// loadMessage turns one settled message into items.
func (t *Transcript) loadMessage(id string, m message) {
	switch m.Role {
	case "user":
		text, _ := m.text()
		t.Items = append(t.Items, Item{Kind: KindUser, Key: id, Text: text, Attachments: m.Attachments, Done: true, echoed: true})
	case "assistant":
		t.finishAssistant(-1, id, m)
	case "toolResult":
		t.endTool(m.ToolCallID, m.ToolName, nil, resultFromContent(m), m.IsError, toolImages(m.raw), toolFiles(m.raw))
	case "bashExecution":
		// The user's own command, not the bot's: with what it printed in
		// full, as in the window it was typed in (finishShell).
		res := client.ShellResult{Output: m.Output, Cancelled: m.Cancelled, Truncated: m.Truncated}
		if m.ExitCode != nil {
			res.ExitCode = *m.ExitCode
		}
		t.notice(id, "Server !"+m.Command+"\n"+ShellText(res, nil))
	}
}

func resultFromContent(m message) string { return blocksText(m.Content) }

// finishAssistant stores a complete assistant message: into the item at
// idx when it was streamed, else as a new item. Its tool calls become
// tool items right after it.
func (t *Transcript) finishAssistant(idx int, id string, m message) {
	text, thinking := m.text()
	if isBudgetError(m) && t.lastAssistantError() == m.ErrorMessage && (idx < 0 || idx == len(t.Items)-1) {
		// pi retries a refused budget request; the same sentence is not
		// a new answer. Ordinary provider errors stay as distinct entries.
		if idx >= 0 && idx < len(t.Items) {
			t.Items[idx].Done = true
		}
		return
	}
	if idx < 0 {
		t.Items = append(t.Items, Item{Kind: KindAssistant, Key: id})
		idx = len(t.Items) - 1
	}
	it := &t.Items[idx]
	if text != "" || it.Text == "" {
		it.Text = text
	}
	if thinking != "" || it.Thinking == "" {
		it.Thinking = thinking
	}
	it.Done = true
	if m.Model != "" {
		it.Provider, it.Model = m.Provider, m.Model
	}
	if it.Stats = m.Stats; m.Stats != nil && m.Stats.ContextTokens > 0 {
		t.Context = m.Stats.ContextTokens
	}
	if m.StopReason == "error" {
		it.Err = m.ErrorMessage
		if it.Err == "" {
			it.Err = "The model returned an error."
		}
	}
	for _, b := range m.blocks() {
		if b.Type == "toolCall" {
			t.ensureTool(b.ID, b.Name, b.Arguments)
		}
	}
}

// ensureTool finds the tool item with this call id or appends it.
func (t *Transcript) ensureTool(id, name string, args json.RawMessage) *Item {
	for i := len(t.Items) - 1; i >= 0; i-- {
		if t.Items[i].Kind == KindTool && t.Items[i].Key == id {
			if len(args) > 0 && len(t.Items[i].Args) == 0 {
				t.Items[i].Args, t.Items[i].Label = args, ToolLabel(name, args)
			}
			return &t.Items[i]
		}
	}
	t.Items = append(t.Items, Item{Kind: KindTool, Key: id, ToolName: name, Args: args, Label: ToolLabel(name, args)})
	return &t.Items[len(t.Items)-1]
}

// endTool pairs a result with its call by id.
func (t *Transcript) endTool(id, name string, args json.RawMessage, output string, isErr bool, images []ToolImage, files []ToolFile) {
	it := t.ensureTool(id, name, args)
	if !it.Started.IsZero() && it.Took == 0 {
		it.Took = max(t.now().Sub(it.Started), time.Nanosecond)
	}
	it.Output, it.IsError, it.Finished = output, isErr, true
	if len(images) > 0 {
		it.Images = images
	}
	if len(files) > 0 {
		it.Files = files
	}
}

// notice appends a client-side line, or replaces the one with the same
// key so repeated events (retries) do not pile up.
func (t *Transcript) notice(key, text string) {
	text = client.Printable(text)
	for i := range t.Items {
		if t.Items[i].Kind == KindNotice && t.Items[i].Key == key {
			t.Items[i].Text = text
			return
		}
	}
	t.Items = append(t.Items, Item{Kind: KindNotice, Key: key, Text: text, Done: true})
}

// NoticeFirst puts a line of the client's own at the top of the
// transcript ("Branched from …"), or replaces the one with that key.
func (t *Transcript) NoticeFirst(key, text string) {
	for i := range t.Items {
		if t.Items[i].Kind == KindNotice && t.Items[i].Key == key {
			t.Items[i].Text = client.Printable(text)
			return
		}
	}
	t.Items = append([]Item{{Kind: KindNotice, Key: key, Text: client.Printable(text), Done: true}}, t.Items...)
	if t.cur >= 0 {
		t.cur++ // the streamed item moved down by one
	}
}

// Notice adds a line of the client's own to the transcript.
func (t *Transcript) Notice(key, text string) { t.notice(key, text) }

// Result tells the caller what an event did beyond changing Items.
type Result struct {
	// Restored holds the texts of this client's queued messages that
	// the server removed (stop); they belong back in the composer.
	Restored []string
	// RestoredFiles are the files of those messages, by upload id.
	RestoredFiles []Attachment
	Settled       bool // agent_settled: the run is over
}

// Apply reduces one event.
func (t *Transcript) Apply(ev Event) Result {
	var res Result
	switch ev.Type {
	case "agent_start":
		t.Running = true
	case "agent_settled":
		t.settle(ev.Aborted)
		res.Settled = true
	case "message_start":
		t.messageStart(parseMessage(ev.Message), ev.ClientID)
	case "message_update":
		t.messageUpdate(ev)
	case "message_end":
		t.messageEnd(parseMessage(ev.Message), ev.ClientID)
	case "tool_execution_start":
		it := t.ensureTool(ev.ToolCallID, ev.ToolName, ev.Args)
		it.Finished = false
		if it.Started.IsZero() {
			it.Started = t.now()
		}
	case "tool_execution_update":
		if out := resultText(ev.PartialResult); out != "" {
			t.ensureTool(ev.ToolCallID, ev.ToolName, ev.Args).Output = out
		}
	case "tool_execution_end":
		t.endTool(ev.ToolCallID, ev.ToolName, ev.Args, resultText(ev.Result), ev.IsError, toolImages(ev.Result), toolFiles(ev.Result))
	case "compaction_end":
		// (While it runs, and while the provider is retried, the status
		// line says so: those are states, not parts of the conversation.)
		// The line goes where the conversation stands now, so an earlier
		// one of this session is replaced by it.
		t.dropNotice("compaction")
		t.notice("compaction", textCompacted)
		t.Context = 0
	case "user_shell": // a command someone ran in another window
		t.loadMessage(fmt.Sprintf("shell-%s-%d", ev.ClientID, len(t.Items)), parseMessage(ev.Message))
	case "thinking_changed":
		t.dropNotice("thinking")
		t.notice("thinking", thinkingNote(ev.Thinking))
	case "queue_cleared":
		res.Restored, res.RestoredFiles = t.restoreQueued()
	}
	return res
}

func (t *Transcript) dropNotice(key string) {
	for i := range t.Items {
		if t.Items[i].Kind == KindNotice && t.Items[i].Key == key {
			t.Items = append(t.Items[:i], t.Items[i+1:]...)
			t.cur = -1 // indices moved; the streamed item is found again by messageUpdate
			return
		}
	}
}

// settle ends the run: nothing streams any more. A run the user
// stopped marks its last answer, so the cut-off text is not taken for
// the whole answer.
func (t *Transcript) settle(aborted bool) {
	t.Running = false
	for i := len(t.Items) - 1; aborted && i >= 0 && !delivered(t.Items[i]); i-- {
		if t.Items[i].Kind == KindAssistant {
			t.Items[i].Stopped = true
			break
		}
	}
	if t.cur >= 0 && t.cur < len(t.Items) {
		t.Items[t.cur].Done = true
	}
	t.cur = -1
	for i := range t.Items {
		if t.Items[i].Kind == KindTool {
			t.Items[i].Finished = true
		}
	}
}

func (t *Transcript) messageStart(m message, clientID string) {
	switch m.Role {
	case "assistant":
		if t.lastIsBudgetError() {
			// The retry of a refused request: keep the one error.
			t.cur = len(t.Items) - 1
			t.Items[t.cur].Done = false
			return
		}
		t.Items = append(t.Items, Item{Kind: KindAssistant})
		t.cur = len(t.Items) - 1
	case "user":
		t.userEcho(m, clientID)
	}
}

func (t *Transcript) messageUpdate(ev Event) {
	if ev.AME.Type != "text_delta" && ev.AME.Type != "thinking_delta" {
		return
	}
	if t.cur < 0 || t.cur >= len(t.Items) || t.Items[t.cur].Kind != KindAssistant || t.Items[t.cur].Done {
		// An update without its message_start (a notice was dropped
		// and the index lost, say): continue the last open assistant
		// item or start one.
		t.cur = t.openAssistant()
	}
	delta := client.Printable(ev.AME.Delta)
	if ev.AME.Type == "text_delta" {
		t.Items[t.cur].Text += delta
	} else {
		t.Items[t.cur].Thinking += delta
	}
}

func (t *Transcript) openAssistant() int {
	for i := len(t.Items) - 1; i >= 0; i-- {
		if t.Items[i].Kind == KindAssistant && !t.Items[i].Done {
			return i
		}
		if t.Items[i].Kind == KindUser {
			break
		}
	}
	t.Items = append(t.Items, Item{Kind: KindAssistant})
	return len(t.Items) - 1
}

func (t *Transcript) messageEnd(m message, clientID string) {
	switch m.Role {
	case "assistant":
		idx := t.cur
		if idx < 0 || idx >= len(t.Items) || t.Items[idx].Done {
			idx = t.openAssistant()
		}
		t.finishAssistant(idx, "", m)
		t.cur = -1
	case "user":
		t.userEnd(m, clientID)
	case "toolResult":
		t.endTool(m.ToolCallID, m.ToolName, nil, resultFromContent(m), m.IsError, toolImages(m.raw), toolFiles(m.raw))
	}
}

// userEcho handles message_start of a user message. The server echoes
// the message this client sent. It belongs to the local item already on
// screen, matched by the client id the event carries. A prompt template
// ("/remember x") comes back expanded, so text would not match; the
// bubble keeps what was typed. Only an event without a client id falls
// back to comparing text. A message of another client becomes a new
// item. The item stays "open" until its message_end.
func (t *Transcript) userEcho(m message, clientID string) {
	t.echoes++
	text, _ := m.text()
	for i := range t.Items {
		it := &t.Items[i]
		if it.Kind != KindUser || it.ClientID == "" || it.echoed {
			continue
		}
		byID := clientID != "" && it.ClientID == clientID
		byText := clientID == "" && strings.TrimSpace(it.Text) == strings.TrimSpace(text)
		if byID || byText {
			it.echoOrder = t.echoes
			it.echoed, it.Done, it.open = true, true, true
			if it.State == Sending || it.State == Queued {
				it.State = Sent // delivered, whatever the ack's order
			}
			if len(m.Attachments) > 0 {
				it.Attachments = m.Attachments
			}
			t.moveToEnd(i)
			return
		}
	}
	t.Items = append(t.Items, Item{Kind: KindUser, Text: text, Attachments: m.Attachments,
		remoteID: clientID, echoOrder: t.echoes, echoed: true, open: true})
}

func (it *Item) promptID() string { return first(it.ClientID, it.remoteID) }

// moveToEnd puts the user item i where the conversation has it: after
// what the bot wrote before it read the message. A message queued
// during a run was put on screen when it was typed, above the rest of
// that answer; the history has it below, and so has the screen from
// here on. Other messages still waiting keep their place behind it.
func (t *Transcript) moveToEnd(i int) {
	last := -1
	for j := i + 1; j < len(t.Items); j++ {
		if k := t.Items[j].Kind; k == KindAssistant || k == KindTool {
			last = j
		}
	}
	if last < 0 {
		return
	}
	it := t.Items[i]
	copy(t.Items[i:last], t.Items[i+1:last+1])
	t.Items[last] = it
	if t.cur > i && t.cur <= last {
		t.cur--
	}
}

// userEnd closes the user item that message_start opened; a message_end
// without a start (a replay that began mid-message) is handled as a
// whole message.
func (t *Transcript) userEnd(m message, clientID string) {
	for i := len(t.Items) - 1; i >= 0; i-- {
		it := &t.Items[i]
		if it.Kind != KindUser || !it.open {
			continue
		}
		if id := it.promptID(); id == "" {
			it.remoteID = clientID
		} else if clientID != "" && id != clientID {
			continue
		}
		it.open, it.Done = false, true
		return
	}
	t.userEcho(m, clientID)
	t.userEnd(m, clientID)
}

// AddLocalUser puts a message of this client on screen as "sending".
func (t *Transcript) AddLocalUser(clientID, text string, atts []Attachment) {
	t.Items = append(t.Items, Item{Kind: KindUser, Key: clientID, ClientID: clientID, Text: text, Attachments: atts, State: Sending})
}

// Ack records the server's answer to a prompt.
func (t *Transcript) Ack(clientID, disposition string) {
	it := t.local(clientID)
	if it == nil || it.State == Failed || it.echoed {
		return // the echo may come before the ack; it already says "sent"
	}
	if it.dupOfHistory && !t.Running {
		t.RemoveLocal(clientID) // the history already shows it
		return
	}
	it.command = disposition == "handled" || disposition == "builtin"
	if disposition == "queued" {
		it.State = Queued
	} else {
		it.State = Sent
	}
}

// FailSend marks a message as not sent.
func (t *Transcript) FailSend(clientID, msg string) {
	if it := t.local(clientID); it != nil {
		it.State, it.FailMsg = Failed, client.Printable(msg)
	}
}

// FailTaken marks the messages that the assistant had taken and not read
// when its process died. Nothing else would ever come for them.
func (t *Transcript) FailTaken(msg string) {
	for i := range t.Items {
		it := &t.Items[i]
		if it.Kind == KindUser && it.ClientID != "" && !it.echoed && !it.command && (it.State == Queued || it.State == Sent) {
			it.State, it.FailMsg = Failed, client.Printable(msg)
		}
	}
}

// Outstanding returns the unacknowledged messages, to send them again
// after a reconnect (the server acks a repeated client id without
// running it twice).
func (t *Transcript) Outstanding() []Item {
	var out []Item
	for _, it := range t.Items {
		if it.Kind == KindUser && it.ClientID != "" && it.State == Sending {
			out = append(out, it)
		}
	}
	return out
}

func (t *Transcript) local(clientID string) *Item {
	for i := len(t.Items) - 1; i >= 0; i-- {
		if t.Items[i].Kind == KindUser && t.Items[i].ClientID == clientID {
			return &t.Items[i]
		}
	}
	return nil
}

// RemoveLocal deletes a local message (a failed one whose text went
// back to the composer).
func (t *Transcript) RemoveLocal(clientID string) {
	for i := range t.Items {
		if t.Items[i].Kind == KindUser && t.Items[i].ClientID == clientID {
			t.Items = append(t.Items[:i], t.Items[i+1:]...)
			t.cur = -1
			return
		}
	}
}

// restoreQueued handles queue_cleared. Stop clears the whole queue, so
// every message of this client that is still queued is gone; its typed
// text and its files go back to the composer. The event's own texts are not used:
// they are pi's (a template arrives expanded) and may belong to another
// client, whose composer is its own business.
func (t *Transcript) restoreQueued() (restored []string, files []Attachment) {
	for i := 0; i < len(t.Items); i++ {
		it := t.Items[i]
		if it.Kind == KindUser && it.ClientID != "" && !it.echoed && it.State == Queued {
			if it.Text != "" { // a message can be files alone
				restored = append(restored, it.Text)
			}
			files = append(files, it.Attachments...)
			t.Items = append(t.Items[:i], t.Items[i+1:]...)
			t.cur = -1
			i--
		}
	}
	return restored, files
}

// LastAnswer returns the text of the last assistant message that has
// any, for Ctrl-Y.
func (t *Transcript) LastAnswer() string {
	for i := len(t.Items) - 1; i >= 0; i-- {
		if t.Items[i].Kind == KindAssistant && strings.TrimSpace(t.Items[i].Text) != "" {
			return t.Items[i].Text
		}
	}
	return ""
}

// RemoveNotice deletes the notice with this key.
func (t *Transcript) RemoveNotice(key string) { t.dropNotice(key) }

// MarkFollowUp records that a local message was sent as a follow-up.
func (t *Transcript) MarkFollowUp(clientID string) {
	if it := t.local(clientID); it != nil {
		it.FollowUp = true
	}
}

// LastFailed returns the newest message of this client that was not
// sent, or nil.
func (t *Transcript) LastFailed() *Item {
	for i := len(t.Items) - 1; i >= 0; i-- {
		if t.Items[i].Kind == KindUser && t.Items[i].State == Failed {
			return &t.Items[i]
		}
	}
	return nil
}

// Unanswered returns the last message of the conversation if it is a
// question nothing answered: the run was interrupted (a restart, a
// crash) and its partial answer was never saved. Lines of the client's
// own after it do not count; a message still on its way does.
func (t *Transcript) Unanswered() *Item {
	for i := len(t.Items) - 1; i >= 0; i-- {
		it := &t.Items[i]
		switch {
		case it.Kind == KindNotice:
			continue
		case delivered(*it) && it.State != Failed:
			return it
		}
		return nil
	}
	return nil
}
