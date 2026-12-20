package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"
	"golang.org/x/term"

	"git.buetow.org/assistants/internal/bots"
	"git.buetow.org/assistants/internal/client"
	"git.buetow.org/assistants/internal/sessions"
	"git.buetow.org/assistants/internal/tui"
)

// Timings of an ask run.
const (
	// handledGrace is how long to keep reading after a command was
	// "handled" or "builtin": its notify text may arrive just after the ack.
	handledGrace = 300 * time.Millisecond
	// abortGrace is how long to wait for agent_settled after an abort
	// before giving up (the timeout case; Ctrl-C twice exits at once).
	abortGrace  = 5 * time.Second
	maxResumes  = 3
	simStatusID = "mac-studio-sim"
)

// askRun is one `assistants ask` invocation.
type askRun struct {
	o              *askOptions
	c              *client.Client
	stdout, stderr io.Writer
	progress       bool // progress lines go to stderr: it is a terminal, and not --quiet
	sig            <-chan os.Signal
	stopSignals    func()

	res     askResult
	out     *answerWriter
	started time.Time
	tools   map[string]int // tool call id → index in res.Tools

	botID, clientID string
	attachments     []string
	acked, noRun    bool
	openRunning     bool
	epoch           string // of the first opening; a different one is a restart
	interrupted     bool
	timedOut        bool
	lastErr         string
	notes           []string // notify texts: the answer of a command that starts no run

	// What the bot's browser asks before it sends (ask_confirm.go):
	// the questions that wait, the terminal they are answered on (nil:
	// there is none) and its lines.
	asks      []client.Confirmation
	confirmIn io.Reader
	lines     chan string
}

// notifyInterrupt delivers Ctrl-C as a channel. Ctrl-C is the user
// stopping a run that costs tokens, so it is handled, not fatal.
func notifyInterrupt() <-chan os.Signal {
	ch := make(chan os.Signal, 2)
	signal.Notify(ch, os.Interrupt)
	return ch
}

func newAskRun(o *askOptions, c *client.Client, stdout, stderr io.Writer) *askRun {
	r := &askRun{o: o, c: c, stdout: stdout, stderr: stderr, tools: map[string]int{},
		stopSignals: func() {}, clientID: bots.NewID()}
	r.progress = isTTY(stderr) && !o.quiet
	r.res.Tools = []toolInfo{}
	var w io.Writer = stdout
	var render *tui.Renderer
	switch {
	case o.asJSON || o.asJSONL:
		w = io.Discard // --json prints one object at the end; --jsonl prints records
	case isTTY(stdout):
		render = terminalRenderer(stdout)
	}
	r.out = newAnswerWriter(w, render)
	r.out.activity = terminalActivity(stderr, o.quiet || o.asJSON || o.asJSONL)
	return r
}

// terminalRenderer renders Markdown for a terminal answer, wrapped to
// the terminal width (at most 100 columns, which reads better).
func terminalRenderer(stdout io.Writer) *tui.Renderer {
	width := 80
	if f, ok := stdout.(*os.File); ok {
		if w, _, err := term.GetSize(int(f.Fd())); err == nil && w > 0 {
			width = min(w, 100)
		}
	}
	return tui.NewRenderer(width-2, tui.GlamourStyle(os.Getenv("NO_COLOR") != "", lipgloss.HasDarkBackground()))
}

func (r *askRun) note(format string, args ...any) {
	if r.progress {
		if a := r.out.activity; a != nil && a.phase != "" {
			defer a.show(a.phase)
			a.clear()
		}
		// Server and model text goes through args: no escape sequence
		// may reach the terminal (see client.Printable).
		fmt.Fprintln(r.stderr, client.Printable(fmt.Sprintf(format, args...)))
	}
}

// run does the whole call and prints the result; the returned error
// decides the exit code.
func (r *askRun) run() (err error) {
	r.started = time.Now()
	defer func() { r.finish(err) }()
	// Registered after finish, so it runs before it: the result that is
	// printed knows whether the temporary chat could be ended. It runs
	// on every way out, an error and Ctrl-C included.
	defer func() { err = r.endTemp(err) }()
	if err = r.prepare(); err != nil {
		return err
	}
	if err = r.converse(); err == nil && r.res.ChatID != "" && !r.o.temp {
		// Whoever ran ask has the answer in front of them: without this
		// every scripted question would show up as an unread chat. An
		// older server has no such route; nothing depends on it.
		_, _ = r.c.MarkRead(r.botID, r.res.ChatID, time.Time{})
	}
	if err == nil && r.expiredQuestion() {
		// The answer is printed all the same: it says what the bot did
		// instead. A "no" given by a person is their decision, not a failure.
		err = errUnconfirmed
	}
	return err
}

// expiredQuestion reports a confirmation that ran out unanswered.
func (r *askRun) expiredQuestion() bool {
	for _, q := range r.res.Confirmations {
		if q.Answer == "expired" {
			return true
		}
	}
	return false
}

// endTemp deletes the temporary chat of `ask --temp`. A chat that is
// gone already (it ended by itself) is what was wanted. A delete that
// fails is the command's failure when nothing else was: the promise
// was "deleted afterwards".
func (r *askRun) endTemp(err error) error {
	if !r.o.temp || r.res.ChatID == "" {
		return err
	}
	derr := r.c.DeleteChat(r.botID, r.res.ChatID)
	if derr == nil || client.IsNotFound(derr) {
		return err
	}
	fmt.Fprintln(r.stderr, "assistants: the temporary chat could not be ended on the server (it ends by itself when nothing is said in it):", client.Printable(derr.Error()))
	if err == nil {
		return derr
	}
	return err
}

// finish ends the output: the trailing newline of the answer, the
// --json object.
func (r *askRun) finish(err error) {
	r.out.finish()
	if r.noRun {
		for _, n := range r.notes {
			fmt.Fprintln(r.stdout, client.Printable(n)) // a command's reply is its answer
		}
	}
	r.res.Text = r.out.text()
	r.res.DurationMS = time.Since(r.started).Milliseconds()
	if err != nil && !errors.Is(err, errInterrupted) {
		r.res.Error = err.Error()
	}
	if r.o.asJSON {
		data, _ := json.Marshal(r.res)
		fmt.Fprintln(r.stdout, string(data))
	}
}

// prepare finds the bot and chat, applies --name and --model, and
// uploads the attachments.
func (r *askRun) prepare() error {
	bot, err := r.c.Bot(r.o.bot)
	if err != nil {
		return err
	}
	r.botID, r.res.Bot = bot.ID, bot.Name
	chatID, err := r.resolveChat(bot.ID)
	if err != nil {
		return err
	}
	r.res.ChatID, r.res.Temporary = chatID, r.o.temp
	r.remember(bot.ID, chatID)
	if r.o.name != "" {
		if err := r.c.RenameChat(bot.ID, chatID, r.o.name); err != nil {
			return fmt.Errorf("naming the chat: %w", err)
		}
	}
	if r.o.model != "" {
		if err := r.c.SetModel(bot.ID, chatID, r.o.model); err != nil {
			return fmt.Errorf("switching to %s: %w", r.o.model, err)
		}
	}
	return r.upload()
}

// remember keeps the chat for `ask -c last` and names it on stderr. A
// temporary chat is neither written to the state file nor named by an
// id that is good for nothing afterwards.
func (r *askRun) remember(botID, chatID string) {
	if r.o.temp {
		if !r.o.quiet {
			fmt.Fprintln(r.stderr, "temporary chat: not saved on this server, still sent to the model provider; deleted afterwards")
		}
		return
	}
	updateState(func(s *lastState) {
		if s.Ask == nil {
			s.Ask = map[string]string{}
		}
		s.Ask[botID] = chatID
	})
	if !r.o.quiet {
		fmt.Fprintf(r.stderr, "chat %s\n", chatID)
	}
}

// newTempChat makes the temporary chat of --temp. A server before
// level 4 is not asked: it would make an ordinary chat, which is kept.
// A server that makes none right now said why with its info: that
// sentence is the answer, without a create that could only be refused
// with the same words. A refused create (429 temporary_limit) is a
// sentence too, and gets the way to the chats that are in the way.
func (r *askRun) newTempChat(botID string) (string, error) {
	info, err := r.c.Info()
	if err != nil {
		return "", err
	}
	if !info.Supports(4) {
		return "", client.ErrTooOld4
	}
	if off := info.TemporaryOff(); off != "" {
		return "", &client.Error{Status: 403, Code: "temporary_off", Message: off}
	}
	chat, err := r.c.CreateTemporaryChat(botID)
	var refused *client.Error
	if client.IsTemporaryLimit(err) && errors.As(err, &refused) {
		limit := *refused
		limit.Message += " In `assistants chat`, /temp list shows them and /temp end-all ends them."
		return "", &limit
	}
	if err != nil {
		return "", err
	}
	return chat.ID, nil
}

// scope is the temporary chat the attachments are uploaded for; "" for
// an ordinary upload.
func (r *askRun) scope() string {
	if r.o.temp {
		return r.res.ChatID
	}
	return ""
}

// resolveChat turns -c into a chat id: none makes a new chat, "last"
// the one this bot's last ask used (a new chat if there is none yet).
// --temp makes a temporary chat.
func (r *askRun) resolveChat(botID string) (string, error) {
	if r.o.temp {
		return r.newTempChat(botID)
	}
	chat := r.o.chat
	if chat == "last" {
		chat = loadState().Ask[botID]
	}
	if chat != "" {
		return chat, nil
	}
	info, err := r.c.CreateChat(botID)
	if err != nil {
		return "", err
	}
	return info.ID, nil
}

func (r *askRun) upload() error {
	for _, file := range r.o.files {
		up, err := r.c.UploadFileFor(r.scope(), file)
		if err != nil {
			return fmt.Errorf("%s: %w", file, err)
		}
		r.attachments = append(r.attachments, up.ID)
	}
	if r.o.stdin != "" {
		up, err := r.c.UploadBytesFor(r.scope(), "stdin.txt", []byte(r.o.stdin))
		if err != nil {
			return fmt.Errorf("uploading the piped text: %w", err)
		}
		r.attachments = append(r.attachments, up.ID)
	}
	return nil
}

// recItem is what the reader goroutine hands over.
type recItem struct {
	rec *client.Record
	raw []byte
	err error
}

// pump reads records until the connection ends; the error comes last.
func pump(s *client.Stream) <-chan recItem {
	ch := make(chan recItem, 16)
	go func() {
		defer close(ch)
		for {
			rec, raw, err := s.NextRaw()
			ch <- recItem{rec: rec, raw: raw, err: err}
			if err != nil {
				return
			}
		}
	}()
	return ch
}

// converse sends the prompt and follows the stream until the run has
// settled, Ctrl-C, or the timeout.
func (r *askRun) converse() error {
	r.out.activity.show("Sending…")
	defer r.out.activity.clear()
	stream, err := r.c.Stream(context.Background(), r.botID, r.res.ChatID, 0, "")
	if err != nil {
		return err
	}
	defer func() { stream.Close() }()
	ch := pump(stream)
	var timeout, grace <-chan time.Time
	if r.o.timeout > 0 {
		timeout = time.After(r.o.timeout)
	}
	opened, resumes := false, 0
	for {
		select {
		case it, ok := <-ch:
			if !ok || it.err != nil {
				if r.canResume(it, resumes) {
					resumes++
					if stream, ch, err = r.resume(stream); err != nil {
						return err
					}
					continue
				}
				return streamError(it)
			}
			done, err := r.onRecord(stream, it, &opened)
			if done || err != nil {
				return err
			}
			if r.noRun && grace == nil {
				grace = time.After(handledGrace)
			}
		case line, ok := <-r.lines:
			r.onAnswerLine(line, ok)
		case <-r.sig:
			if r.interrupted {
				return errInterrupted // the second Ctrl-C: out at once
			}
			r.onInterrupt(stream)
		case <-timeout:
			timeout, r.timedOut, r.res.Aborted = nil, true, true
			_ = stream.Abort()
			grace = time.After(abortGrace)
		case <-grace:
			if r.timedOut {
				return errTimeout
			}
			return nil // the grace after a command that starts no run
		}
	}
}

// onInterrupt handles the first Ctrl-C: stop the run, so it stops
// spending tokens, and wait for it to settle.
func (r *askRun) onInterrupt(stream *client.Stream) {
	r.out.activity.clear()
	r.interrupted, r.res.Aborted = true, true
	fmt.Fprintln(r.stderr, "stopping the run… (Ctrl-C again to exit now)")
	_ = stream.Abort()
}

// streamError is the error that ended the stream.
func streamError(it recItem) error {
	if it.err != nil {
		return it.err
	}
	return errors.New("the connection closed")
}

// canResume reports whether a lost connection is worth reconnecting:
// not once the run is over, and not for the server closing the chat.
func (r *askRun) canResume(it recItem, resumes int) bool {
	if it.rec != nil && it.rec.Type == "closed" {
		return false
	}
	return resumes < maxResumes && !r.interrupted && !r.timedOut
}

// resume reconnects after the seq and epoch seen so far.
func (r *askRun) resume(old *client.Stream) (*client.Stream, <-chan recItem, error) {
	seq, epoch := old.Seq, old.Epoch
	_ = old.Close()
	time.Sleep(time.Second)
	s, err := r.c.Stream(context.Background(), r.botID, r.res.ChatID, seq, epoch)
	if err != nil {
		return nil, nil, err
	}
	return s, pump(s), nil
}

// onRecord handles one record; done means the run is over.
func (r *askRun) onRecord(s *client.Stream, it recItem, opened *bool) (bool, error) {
	rec := it.rec
	if r.o.asJSONL {
		fmt.Fprintln(r.stdout, strings.TrimSpace(string(it.raw)))
	}
	switch rec.Type {
	case "history", "resumed":
		return r.onOpening(s, rec, opened)
	case "ack":
		if rec.ClientID == r.clientID {
			return false, r.onAck(rec.Disposition)
		}
	case "error":
		if rec.ClientID == r.clientID || rec.ClientID == "" {
			return false, errors.New(rec.Message)
		}
	case "":
		ev := tui.DecodeEvent(rec.Event)
		if r.onConfirmEvent(ev.Type, rec.Event) {
			return false, nil // the browser's question: asked here, or said how to answer
		}
		return r.onEvent(s, ev)
	}
	return false, nil
}

// onOpening sends the prompt once the stream is open. After a
// reconnect it sends it again only if it was never acknowledged; the
// server runs a repeated client id once. A new epoch means the server
// restarted, and the run is gone. A history in the same epoch means
// the run settled while we were away: its answer is in the entries.
func (r *askRun) onOpening(s *client.Stream, rec *client.Record, opened *bool) (bool, error) {
	if *opened {
		if rec.Type == "history" && r.acked {
			return r.onReopened(rec)
		}
	} else {
		r.openRunning, r.epoch = rec.Running, rec.Epoch
	}
	*opened = true
	if r.acked {
		return false, nil
	}
	_, err := s.PromptAs(r.clientID, r.o.prompt, r.attachments, false)
	return false, err
}

// onReopened handles a history after the prompt was acknowledged.
// Another epoch is a restart: the run is gone. The same epoch with no
// run means it finished during the reconnect, so the rest of the answer
// is printed from the entries and the run counts as done. Still running
// in the same epoch means events were lost (the ring moved on); that is
// an error, since replaying would repeat text already printed.
func (r *askRun) onReopened(rec *client.Record) (bool, error) {
	switch {
	case rec.Epoch != r.epoch:
		return false, errors.New("the server restarted during the run")
	case rec.Running:
		return false, errors.New("lost events while reconnecting")
	}
	full := finalAnswer(rec.Entries)
	printed := client.Printable(r.out.text()) // the entries are printable already
	if !strings.HasPrefix(full, printed) {
		return false, errors.New("the connection was lost and the answer cannot be completed")
	}
	r.out.delta(full[len(printed):])
	return true, r.lastErrOrNil()
}

func (r *askRun) lastErrOrNil() error {
	if r.lastErr != "" {
		return errors.New(r.lastErr)
	}
	return nil
}

// finalAnswer joins the assistant messages after the last user message,
// the way answerWriter separates them.
func finalAnswer(entries []sessions.Entry) string {
	tr := tui.NewTranscript()
	tr.LoadEntries(entries)
	var parts []string
	for _, it := range tr.Items {
		switch it.Kind {
		case tui.KindUser:
			parts = nil
		case tui.KindAssistant:
			if it.Text != "" {
				parts = append(parts, it.Text)
			}
		}
	}
	return strings.Join(parts, "\n\n")
}

// onAck records how the server took the prompt. "handled" and "builtin"
// mean no run follows: the command's reply (a notify) is the answer.
func (r *askRun) onAck(disposition string) error {
	r.acked = true
	if disposition == "handled" || disposition == "builtin" {
		r.noRun = true
	}
	return nil
}

// onEvent handles one pi or server event.
func (r *askRun) onEvent(s *client.Stream, ev tui.Event) (bool, error) {
	switch ev.Type {
	case "starting":
		r.note("waking %s…", r.res.Bot)
		r.waitFor("Waking up…")
	case "agent_start", "auto_retry_end", "compaction_end":
		r.waitFor("Thinking…")
	case "compaction_start":
		r.waitFor("Summarising…")
	case "auto_retry_start":
		r.waitFor("Retrying…")
	case "message_start":
		if messageRole(ev.Message) == "assistant" {
			r.out.newMessage()
			r.lastErr = ""
		}
	case "message_update":
		if ev.AME.Type == "thinking_delta" {
			r.waitFor("Thinking…")
		}
		if ev.AME.Type == "text_delta" {
			r.out.delta(ev.AME.Delta)
		}
	case "message_end":
		if e := assistantError(ev.Message); e != "" {
			r.lastErr = e
		}
	case "tool_execution_start":
		r.toolStart(ev)
		r.waitFor(tui.ToolPhase(ev.ToolName))
	case "tool_execution_end":
		r.waitFor("Thinking…")
		if i, ok := r.tools[ev.ToolCallID]; ok {
			r.res.Tools[i].IsError = ev.IsError
		}
	case "extension_ui_request":
		r.onExtensionUI(s, ev)
	case "error":
		return r.onErrorEvent(ev)
	case "agent_settled":
		if !r.openRunning || r.acked {
			return true, r.settled(ev)
		}
	}
	return false, nil
}

func (r *askRun) waitFor(phase string) {
	if !r.interrupted && len(r.asks) == 0 {
		r.out.activity.show(phase)
	}
}

func (r *askRun) toolStart(ev tui.Event) {
	label := tui.ToolLabel(ev.ToolName, ev.Args)
	r.tools[ev.ToolCallID] = len(r.res.Tools)
	r.res.Tools = append(r.res.Tools, toolInfo{ID: ev.ToolCallID, Name: ev.ToolName, Label: label, Args: ev.Args})
	r.note("  · %s", label)
}

// onExtensionUI answers dialogs "cancelled" (a one-shot command has no
// one to ask), shows the simulated models' pacing, and keeps notices.
func (r *askRun) onExtensionUI(s *client.Stream, ev tui.Event) {
	switch ev.Method {
	case "select", "confirm", "input", "editor":
		_ = s.AnswerDialog(ev.ID, map[string]any{"cancelled": true})
	case "notify":
		if text := ev.MessageText(); text != "" {
			r.notes = append(r.notes, text)
			r.note("  %s", text)
		}
	case "setStatus":
		if ev.StatusKey == simStatusID && ev.StatusText != "" {
			r.note("  %s", ev.StatusText)
		}
	}
}

// onErrorEvent: a fatal error ends the run as failed; others are noted.
func (r *askRun) onErrorEvent(ev tui.Event) (bool, error) {
	text := ev.MessageText()
	if text == "" {
		text = ev.Code
	}
	if ev.Detail != "" {
		text += ": " + ev.Detail
	}
	if ev.Fatal {
		return true, errors.New(text)
	}
	r.note("  %s", text)
	return false, nil
}

// settled turns agent_settled into the run's outcome.
func (r *askRun) settled(ev tui.Event) error {
	switch {
	case r.timedOut:
		return errTimeout
	case r.interrupted:
		return errInterrupted
	case ev.Aborted:
		r.res.Aborted = true
		return errors.New("the run was stopped")
	case r.lastErr != "":
		return errors.New(r.lastErr)
	}
	return nil
}

// messageRole returns the role of a pi message.
func messageRole(raw json.RawMessage) string {
	var m struct {
		Role string `json:"role"`
	}
	_ = json.Unmarshal(raw, &m)
	return m.Role
}

// assistantError returns the error text of an assistant message that
// ended in one (a provider failure, a used-up budget).
func assistantError(msg json.RawMessage) string {
	var m struct {
		Role         string `json:"role"`
		StopReason   string `json:"stopReason"`
		ErrorMessage string `json:"errorMessage"`
	}
	_ = json.Unmarshal(msg, &m)
	if m.Role != "assistant" || m.StopReason != "error" {
		return ""
	}
	if m.ErrorMessage == "" {
		return "the model returned an error"
	}
	return m.ErrorMessage
}
