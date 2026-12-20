package browse

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// maxChain is how many confirmations one call may need in a row (a
// form whose answer redirects the data to a second site, and so on).
// Past it the rest is answered no: a page that keeps asking is not one
// the user should be walked through.
const maxChain = 4

// confirmMargin is taken off the daemon's own time limit, so that the
// server's "no" at expiry arrives while the daemon still holds the
// request, and the result is the daemon's page and not its timeout.
const confirmMargin = 10 * time.Second

// The daemon's first lines after an answer; this package says the same
// in the words the small models were tested with.
const (
	sentLine    = "The user confirmed. It was sent."
	notSentLine = "The user did NOT confirm. Nothing was sent. Do not try again unless the user asks for it."
	holdMark    = "This sends data."
)

// finish turns a daemon result into the tool's text. While the daemon
// holds a request, the user is asked and the answer given; then the
// files of every step are copied and described.
func (s *Service) finish(c *call, res *Result) string {
	var b strings.Builder
	files := s.keepFiles(c, res)
	for i := 0; res.State == "needs_confirmation" && res.Confirmation != nil; i++ {
		lead, _, _ := strings.Cut(res.Text, holdMark)
		b.WriteString(afterAnswer(lead)) // of a second question: without the first one's outcome
		answer := s.decide(c, res.Confirmation, i)
		next, err := s.Daemon.Confirm(c.ctx, c.caller.BotID, c.caller.ChatID, res.Confirmation.Token, answer == AnswerYes || answer == answerSignIn)
		if err != nil {
			b.WriteString("Error: the confirmation could not be given. Nothing is known to have been sent. Look at the page again before you go on.\n")
			return b.String() + files
		}
		b.WriteString(verdict(answer, res.Confirmation))
		res = next
		files += s.keepFiles(c, res)
	}
	b.WriteString(afterAnswer(res.Text))
	return b.String() + files
}

// Answers this package gives without asking anybody.
const (
	answerSignIn     = "sign-in"    // the request carries the login the user has just allowed
	answerUnattended = "unattended" // a scheduled run: nobody to ask
	answerChain      = "chain"      // more questions in a row than a person should get
)

// decide gets the answer to one held request: the user's, or one of the
// server's own where the user is not to be asked.
func (s *Service) decide(c *call, held *Confirmation, round int) string {
	switch {
	case round >= maxChain:
		return answerChain
	case !held.NoGrant && c.sess.takeGrant(held.Requests):
		return answerSignIn
	case c.caller.Unattended != nil && c.caller.Unattended():
		// The policy was applied by the daemon already: what is held
		// here is what the bot may not send without a person.
		return answerUnattended
	}
	floor := s.minWait
	if floor <= 0 {
		floor = 5 * time.Second
	}
	wait := max(time.Duration(held.ExpiresIn)*time.Second-confirmMargin, floor)
	// The summary is the daemon's, with secrets shown as dots. Scrubbed
	// once more here: it goes to the clients, and into no log.
	ask := &Pending{Kind: KindSubmit, Text: c.sess.scrub(held.Text), Requests: c.sess.scrubRequests(held.Requests)}
	return s.Confirms.Ask(c.ctx, c.caller, ask, wait)
}

// takeGrant reports whether the held requests are the sign-in the user
// allowed a moment ago, and uses the allowance up. Every request must
// be to an origin with a grant and carry a hidden value (the password)
// itself. One request with nothing recognised must not ride along on
// the sign-in's yes: a page that also posts a transformed copy of the
// password is asked about, not let through.
func (sess *session) takeGrant(raw json.RawMessage) bool {
	var reqs []heldRequest
	if json.Unmarshal(raw, &reqs) != nil || len(reqs) == 0 {
		return false
	}
	sess.mu.Lock()
	defer sess.mu.Unlock()
	if len(reqs) != 1 {
		return false // the one yes is for one request, not a grouped pair
	}
	for _, r := range reqs {
		if sess.grants[r.Origin] <= 0 {
			return false
		}
		masked := false
		for _, f := range r.Fields {
			masked = masked || f.Masked
		}
		if !masked {
			return false
		}
	}
	for _, r := range reqs {
		sess.grants[r.Origin]--
	}
	return true
}

// verdict is the sentence the model reads about a confirmation. The
// first is the wording the small models were tested with; the others
// say as plainly what did not happen and what to tell the user.
func verdict(answer string, held *Confirmation) string {
	const lead = "This sends a form. "
	switch answer {
	case AnswerYes:
		return lead + "Waiting for the user's confirmation… confirmed. The form was sent.\n"
	case answerSignIn:
		return lead + "The user has allowed this sign-in. The form was sent.\n"
	case AnswerNo:
		return lead + "The user was asked to confirm and said NO. Nothing was sent. Do not try again unless the user asks for it.\n"
	case AnswerExpired:
		return lead + fmt.Sprintf("The user was asked to confirm and did not answer within %d seconds, so nothing was sent. "+
			"Tell the user that the form was not sent because they did not confirm; do not try again unless they ask for it.\n", held.ExpiresIn)
	case answerUnattended:
		return lead + "This is a scheduled run and nobody is here to confirm, so nothing was sent. Say in your answer that the form was NOT sent and why.\n"
	case answerChain:
		return lead + "The page asked to send data too many times in a row, so nothing more was sent. Tell the user.\n"
	}
	return lead + "The run was stopped before the user confirmed. Nothing was sent.\n"
}

// afterAnswer drops the daemon's own first line about the answer: the
// verdict above has said it.
func afterAnswer(text string) string {
	for _, line := range []string{sentLine, notSentLine} {
		if rest, ok := strings.CutPrefix(text, line); ok {
			return strings.TrimPrefix(rest, "\n")
		}
	}
	return text
}
