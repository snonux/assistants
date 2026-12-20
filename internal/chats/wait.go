package chats

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"git.buetow.org/assistants/internal/sessions"
)

// runOverLocked wakes whoever waits for the run in flight to end.
func (c *Chat) runOverLocked() {
	c.stopLaptopLocked()
	c.unattended = false // whoever writes next in this chat is a person
	if c.over != nil {
		close(c.over)
		c.over = nil
	}
}

// RunDone identifies the active run and closes when it ends. An idle
// chat has no run channel.
func (c *Chat) RunDone() <-chan struct{} {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.over
}

// Wait returns when the chat has no run in flight: at once when there is
// none, otherwise when the run settled, its process died (an error), or
// ctx is over (ctx's error; the run goes on).
//
// It is how a caller that is no client follows a run. Subscribing would
// do too, but a subscriber is somebody who can answer an extension's
// dialog: with one present dialogs wait instead of being cancelled, and
// a run nobody watches would hang on the first question.
func (c *Chat) Wait(ctx context.Context) error {
	over := c.RunDone()
	if over != nil {
		select {
		case <-over:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.died != "" {
		return errors.New(c.died)
	}
	return nil
}

// abortWait is how long stopping a run that took too long may take.
const abortWait = 15 * time.Second

// RunOnce is a whole unattended run: a new chat of the bot with the
// given name, the prompt, and the wait for the answer. It returns the
// chat's id (also with an error, once the chat exists) and what went
// wrong: the prompt was not taken, the process died, the answer ended
// in an error, or ctx ended first, in which case the run is stopped.
// made, when given, hears the chat's id as soon as there is one, so the
// caller can say whose chat it is while the run is still in flight.
// model ("provider/id") is what the chat's process is started with; ""
// leaves it to the bot's profile as it is at this moment (spawnFor
// reads the profile when the process starts, and nothing is copied
// before). thinking is the same for the thinking level: "" is the
// bot's, and "off" is a level of its own.
func (m *Manager) RunOnce(ctx context.Context, botID, name, prompt, model, thinking string, made func(chatID string)) (string, error) {
	c, err := m.create(botID, func(c *Chat) {
		c.unattended = true // nobody watches: the browser asks no one (see Unattended)
		c.presetName = name // taken with the first message, as a branch's name is
		if validModel(model) {
			c.presetModel = model
		}
		c.presetThinking = strings.ToLower(strings.TrimSpace(thinking))
	})
	if err != nil {
		return "", err
	}
	if made != nil {
		made(c.ID)
	}
	if _, err := c.Prompt(ctx, prompt, nil, false); err != nil {
		return c.ID, err
	}
	if err := c.Wait(ctx); err != nil {
		if ctx.Err() != nil {
			stop, cancel := context.WithTimeout(context.Background(), abortWait)
			defer cancel()
			_ = c.Abort(stop)
		}
		return c.ID, err
	}
	sess, err := m.sessions.Read(botID, c.ID)
	if err != nil {
		return c.ID, errors.New("the assistant gave no answer")
	}
	return c.ID, AnswerError(sess)
}

// AnswerError says what went wrong with a chat's newest answer: there
// is none, or the model's request failed (pi records that as a message
// with stopReason "error"). Nil for an answer that is one.
func AnswerError(sess *sessions.Session) error {
	for i := len(sess.Entries) - 1; i >= 0; i-- {
		e := sess.Entries[i]
		if e.Type != "message" || sessions.Role(e.Message) != "assistant" {
			continue
		}
		var m struct {
			StopReason   string `json:"stopReason"`
			ErrorMessage string `json:"errorMessage"`
		}
		_ = json.Unmarshal(e.Message, &m)
		if m.StopReason != "error" {
			return nil
		}
		if m.ErrorMessage == "" {
			m.ErrorMessage = "the model's answer ended in an error"
		}
		if friendly := budgetErrorText(m.ErrorMessage); friendly != "" {
			return errors.New(friendly)
		}
		if r := []rune(m.ErrorMessage); len(r) > 300 {
			m.ErrorMessage = string(r[:300]) + "…"
		}
		return errors.New(m.ErrorMessage)
	}
	return errors.New("the assistant gave no answer")
}

// The server's daily caps, in the words the clients show. pi records a
// refused request as an assistant error, so a scheduled run's error
// must be the same sentence the chat shows.
const (
	budgetUsedText    = "The daily LLM budget of this server is used up."
	spendingLimitText = "The daily spending limit of this server is reached: models that are billed per request answer again tomorrow."
)

func budgetErrorText(s string) string {
	low := strings.ToLower(s)
	switch {
	case strings.Contains(low, "daily llm budget"):
		return budgetUsedText
	case strings.Contains(low, "daily spending limit"):
		return spendingLimitText
	}
	return ""
}
