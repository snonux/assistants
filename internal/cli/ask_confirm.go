package cli

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"

	"git.buetow.org/assistants/internal/client"
)

// What `assistants ask` does when the bot's browser asks before it
// sends something (docs/API.md, "Browser and vault"). On a terminal
// the question is shown on stderr and answered there with y or n; the
// Enter key alone is no answer, so that a line typed ahead cannot send
// a form. Without a terminal nobody can be asked here: the command
// says how to answer from elsewhere (`assistants confirm`) and goes on
// waiting; at the question's deadline the server counts a no, the bot
// says so in its answer, and the result names the question as not
// confirmed.

// confirmInfo is one question of the run in `ask --json`: Answer is
// yes, no, expired or aborted ("" while it waits).
type confirmInfo struct {
	ID     string `json:"id"`
	Kind   string `json:"kind"`
	Origin string `json:"origin"`
	Answer string `json:"answer"`
}

// onConfirmEvent takes the two events of a question; ours is false for
// any other event.
func (r *askRun) onConfirmEvent(kind string, raw json.RawMessage) (ours bool) {
	switch kind {
	case "browser_confirm":
		var q client.Confirmation
		if json.Unmarshal(raw, &q) != nil || q.ID == "" {
			return true
		}
		for _, have := range r.res.Confirmations {
			if have.ID == q.ID {
				return true // replayed after a reconnect
			}
		}
		q = q.Clean()
		r.asks = append(r.asks, q)
		r.res.Confirmations = append(r.res.Confirmations, confirmInfo{ID: q.ID, Kind: q.Kind, Origin: q.Origin()})
		if len(r.asks) == 1 {
			r.showQuestion()
		}
		return true
	case "browser_confirm_closed":
		var closed struct{ ID, Answer string }
		_ = json.Unmarshal(raw, &closed)
		r.closeQuestion(closed.ID, closed.Answer)
		return true
	}
	return false
}

// showQuestion prints the question that is first in line and, on a
// terminal, asks for its answer.
func (r *askRun) showQuestion() {
	r.out.activity.clear()
	q := r.asks[0]
	fmt.Fprintln(r.stderr, "\n"+q.Title())
	for _, row := range confirmLines(q, time.Now()) {
		fmt.Fprintln(r.stderr, "  "+row)
	}
	if r.confirmIn == nil {
		if q.Kind == "mail" {
			fmt.Fprintf(r.stderr, "Approve only this email with assistants confirm %s %s yes --id %s (or: no). Without approval it will not be sent.\n", r.botID, r.res.ChatID, q.ID)
			return
		}
		fmt.Fprintf(r.stderr, "A confirmation is waiting, and there is no terminal to ask on. Answer it from another one:\n  assistants confirm %s %s yes    (or: no)\nWithout an answer it counts as no when its time is up.\n", r.botID, r.res.ChatID)
		return
	}
	if r.lines == nil {
		r.lines = readLines(r.confirmIn)
	}
	r.askAgain()
}

func (r *askRun) askAgain() {
	q := r.asks[0]
	fmt.Fprintf(r.stderr, "%s: type y, or n for \"%s\", then Enter (Enter alone is no answer): ", q.YesLabel(), q.NoLabel())
}

// readLines reads the terminal line by line for as long as the run
// lasts: one reader, so that two questions never race for a line.
func readLines(in io.Reader) chan string {
	ch := make(chan string)
	go func() {
		defer close(ch)
		sc := bufio.NewScanner(in)
		for sc.Scan() {
			ch <- sc.Text()
		}
	}()
	return ch
}

// onAnswerLine takes a line typed while a question waits. Only y, yes,
// n and no are answers.
func (r *askRun) onAnswerLine(line string, ok bool) {
	if !ok {
		r.lines, r.confirmIn = nil, nil // the terminal is gone: nobody to ask from here on
		return
	}
	if len(r.asks) == 0 {
		return // typed ahead of any question: not an answer to the next one
	}
	var yes bool
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "y", "yes":
		yes = true
	case "n", "no":
	default:
		r.askAgain()
		return
	}
	q := r.asks[0]
	err := r.c.AnswerConfirmation(r.botID, r.res.ChatID, q.ID, yes)
	switch {
	case client.IsConfirmationGone(err):
		fmt.Fprintln(r.stderr, client.ConfirmGone)
		r.dropQuestion(q.ID)
	case err != nil:
		fmt.Fprintln(r.stderr, "assistants: the answer was not sent:", client.Printable(err.Error()))
		r.askAgain()
	}
	// Taken: the closing event prints how it ended.
}

// closeQuestion is the end of a question, whoever answered it.
func (r *askRun) closeQuestion(id, answer string) {
	for i := range r.res.Confirmations {
		if r.res.Confirmations[i].ID == id {
			r.res.Confirmations[i].Answer = answer
		}
	}
	for _, q := range r.asks {
		if q.ID != id {
			continue
		}
		if answer == "yes" {
			r.note("  %s", q.Outcome(answer))
		} else {
			// Said also with --quiet and in a script: something the
			// prompt asked for did not happen.
			fmt.Fprintln(r.stderr, "assistants: not confirmed:", q.Outcome(answer))
		}
	}
	r.dropQuestion(id)
}

// dropQuestion takes a question out of the line and shows the next.
func (r *askRun) dropQuestion(id string) {
	for i, q := range r.asks {
		if q.ID != id {
			continue
		}
		r.asks = append(r.asks[:i:i], r.asks[i+1:]...)
		if i == 0 && len(r.asks) > 0 {
			r.showQuestion()
		}
		return
	}
}
