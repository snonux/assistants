// Package direct talks to OpenRouter without an Assistants server.
package direct

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"git.buetow.org/assistants/internal/client"
	"git.buetow.org/assistants/internal/workspace"
)

type message struct {
	Calls   []call `json:"tool_calls,omitempty"`
	CallID  string `json:"tool_call_id,omitempty"`
	Role    string `json:"role"`
	Content string `json:"content"`
}

const (
	maxRounds = 12 // requests per answer
	maxCalls  = 32 // laptop calls per answer
)

// ErrCut marks an answer that ended early. Its text has been delivered
// and is worth keeping.
var ErrCut = errors.New("the answer is incomplete")

// Complete never shares the server's HTTP client, credentials or tools.
// The caller records the exchange once the stream has ended cleanly or
// with ErrCut.
func Complete(ctx context.Context, key, model, persona string, history []client.Exchange, prompt string, delta func(string), local *Local) error {
	messages := opening(persona, history, prompt, local != nil)
	request := map[string]any{"model": model, "stream": true}
	if local != nil {
		request["tools"] = schemas()
	}
	delta = separated(delta)
	calls := 0
	for round := 1; ; round++ {
		last := round == maxRounds || calls >= maxCalls
		if local != nil && last {
			// Ask for the answer with what there is. The tools stay in the
			// request: providers want them next to a history that used them.
			request["tool_choice"] = "none"
		}
		request["messages"] = messages
		reply := message{Role: "assistant"}
		delta("") // a new step
		if err := send(ctx, key, request, delta, &reply); err != nil {
			return err
		}
		if len(reply.Calls) == 0 {
			return nil
		}
		if local == nil {
			return errors.New("the model called a tool although it has none")
		}
		if last {
			return errors.New("the model kept calling laptop tools instead of answering")
		}
		results, err := local.execute(ctx, reply.Calls, calls)
		if err != nil {
			return err
		}
		calls += len(reply.Calls)
		messages = append(append(messages, reply), results...)
	}
}

func opening(persona string, history []client.Exchange, prompt string, laptop bool) []message {
	system := "Direct chat. You have no tools, server files, memory or ability to perform actions."
	if laptop {
		system = workspace.Rule + fmt.Sprintf(" At most %d laptop calls per answer. No server files, tools or memory.", maxCalls)
	}
	if persona != "" {
		system = persona + "\n" + system
	}
	messages := []message{{Role: "system", Content: system}}
	for _, x := range history[max(0, len(history)-40):] {
		messages = append(messages, message{Role: "user", Content: x.Prompt}, message{Role: "assistant", Content: x.Answer})
	}
	return append(messages, message{Role: "user", Content: prompt})
}

// separated puts a blank line between the texts of two steps, which
// would otherwise run together around a tool call. An empty delta starts
// a step. A step's empty lines before its text are dropped: some models
// send one before they call a tool.
func separated(delta func(string)) func(string) {
	earlier, current, lead := false, false, ""
	return func(s string) {
		if s == "" {
			earlier, current, lead = earlier || current, false, ""
			return
		}
		if !current {
			s, lead = lead+s, ""
			text := strings.TrimLeft(s, " \t\r\n")
			indent := s[:len(s)-len(text)]
			s = s[strings.LastIndex(indent, "\n")+1:]
			if text == "" {
				lead = s
				return
			}
		}
		if earlier && !current {
			delta("\n\n")
		}
		current = true
		delta(s)
	}
}

type event struct {
	Error   json.RawMessage `json:"error"`
	Choices []struct {
		Delta struct {
			Calls   []call `json:"tool_calls"`
			Content string `json:"content"`
		} `json:"delta"`
		Finish string `json:"finish_reason"`
	} `json:"choices"`
}

// streamError is for a failure after the status 200 was sent. Its number
// is the status it would have been; its text stays unread, see statusError.
func streamError(raw json.RawMessage) error {
	var e struct {
		Code int `json:"code"`
	}
	if json.Unmarshal(raw, &e) == nil && e.Code >= 400 && e.Code < 600 {
		return statusError(e.Code)
	}
	return errors.New("OpenRouter stream failed")
}

func streamReply(r io.Reader, delta func(string), reply *message) error {
	var content strings.Builder
	finish := ""
	lines := bufio.NewScanner(io.LimitReader(r, 32<<20))
	lines.Buffer(nil, 4<<20)

	for lines.Scan() {
		data, ok := strings.CutPrefix(lines.Text(), "data:")
		if !ok {
			continue
		}
		data = strings.TrimSpace(data)
		if data == "[DONE]" {
			reply.Content = content.String()
			return ending(finish, reply)
		}
		var e event
		if json.Unmarshal([]byte(data), &e) != nil || (e.Error != nil && string(e.Error) != "null") {
			return streamError(e.Error)
		}
		for _, c := range e.Choices {
			if c.Finish != "" {
				finish = c.Finish
			}
			for _, part := range c.Delta.Calls {
				if err := reply.merge(part); err != nil {
					return err
				}
			}
			if c.Finish == "error" {
				return errors.New("OpenRouter could not complete the answer")
			}
			if s := c.Delta.Content; s != "" {
				if content.Len()+len(s) > 8<<20 {
					return errors.New("direct answer exceeds 8 MiB")
				}
				content.WriteString(s)
				delta(s)
			}
		}
	}
	if err := lines.Err(); err != nil {
		return err
	}
	return errors.New("OpenRouter connection closed before the answer finished")
}

// ending judges a finished stream by the reason the model gave.
func ending(finish string, reply *message) error {
	why := map[string]string{
		"length":         "the model reached its length limit",
		"content_filter": "the provider's content filter stopped it",
	}[finish]
	switch {
	case len(reply.Calls) > 0 && why != "":
		return errors.New("no answer: " + why + " in the middle of a laptop tool call")
	case len(reply.Calls) > 0 && finish != "tool_calls":
		return invalid
	case len(reply.Calls) > 0:
		return nil
	case strings.TrimSpace(reply.Content) == "" && why != "":
		return errors.New("no answer: " + why + " before any text")
	case strings.TrimSpace(reply.Content) == "":
		return errors.New("OpenRouter returned no text")
	case why != "":
		return fmt.Errorf("%w: %s", ErrCut, why)
	}
	return nil
}
