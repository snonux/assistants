// Package direct talks to OpenRouter without an Assistants server.
package direct

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"git.buetow.org/assistants/internal/client"
	"git.buetow.org/assistants/internal/workspace"
)

type message struct {
	Calls   []call `json:"tool_calls,omitempty"`
	CallID  string `json:"tool_call_id,omitempty"`
	Role    string `json:"role"`
	Content string `json:"content"`
}

// Complete never shares the server's HTTP client, credentials or tools.
// The caller only records the exchange once the stream has ended cleanly.
func Complete(ctx context.Context, key, model, persona string, history []client.Exchange, prompt string, delta func(string), local *Local) error {
	system := "Direct chat. You have no tools, server files, memory or ability to perform actions."
	if local != nil {
		system = workspace.Rule + " No server files, tools or memory."
	}
	if persona != "" {
		system = persona + "\n" + system
	}
	messages := []message{{Role: "system", Content: system}}
	for _, x := range history[max(0, len(history)-40):] {
		messages = append(messages, message{Role: "user", Content: x.Prompt}, message{Role: "assistant", Content: x.Answer})
	}
	messages = append(messages, message{Role: "user", Content: prompt})
	seen := map[string]bool{}
	for round := 0; round < 12; round++ {
		request := map[string]any{"model": model, "messages": messages, "stream": true}
		if local != nil {
			request["tools"] = schemas()
		}
		reply := message{Role: "assistant"}
		if err := send(ctx, key, request, delta, &reply); err != nil {
			return err
		}
		if len(reply.Calls) == 0 {
			return nil
		}
		if local == nil || len(seen)+len(reply.Calls) > 32 || round == 11 {
			return errors.New("unexpected or excessive tool calls")
		}
		messages = append(messages, reply)
		results, err := local.execute(ctx, reply.Calls, seen)
		if err != nil {
			return err
		}
		messages = append(messages, results...)
	}
	return invalid
}

func send(ctx context.Context, key string, request map[string]any, delta func(string), reply *message) error {
	body, err := json.Marshal(request)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://openrouter.ai/api/v1/chat/completions", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	httpClient := &http.Client{Timeout: 5 * time.Minute, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := httpClient.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("OpenRouter returned HTTP %d", res.StatusCode)
	}
	return streamReply(res.Body, delta, reply)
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
			if len(reply.Calls) > 0 {
				if finish != "tool_calls" {
					return invalid
				}
				return nil
			}
			if content.Len() == 0 {
				return errors.New("OpenRouter returned no text")
			}
			return nil
		}
		var e event
		if json.Unmarshal([]byte(data), &e) != nil || (e.Error != nil && string(e.Error) != "null") {
			return errors.New("OpenRouter stream failed")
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
