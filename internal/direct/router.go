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
)

type message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// Complete never shares the server's HTTP client, credentials or tools.
// The caller only records the exchange once the stream has ended cleanly.
func Complete(ctx context.Context, key, model, persona string, history []client.Exchange, prompt string, delta func(string)) error {
	system := "Direct chat. You have no tools, server files, memory or ability to perform actions."
	if persona != "" {
		system = persona + "\n" + system
	}
	messages := []message{{"system", system}}
	for _, x := range history[max(0, len(history)-40):] {
		messages = append(messages, message{"user", x.Prompt}, message{"assistant", x.Answer})
	}
	messages = append(messages, message{"user", prompt})
	body, err := json.Marshal(map[string]any{"model": model, "messages": messages, "stream": true})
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
	return readAnswer(res.Body, delta)
}

type event struct {
	Error   json.RawMessage `json:"error"`
	Choices []struct {
		Delta struct {
			Content string `json:"content"`
		} `json:"delta"`
		Finish string `json:"finish_reason"`
	} `json:"choices"`
}

func readAnswer(r io.Reader, delta func(string)) error {
	lines := bufio.NewScanner(r)
	lines.Buffer(nil, 4<<20)
	written := 0
	for lines.Scan() {
		data, ok := strings.CutPrefix(lines.Text(), "data:")
		if !ok {
			continue
		}
		data = strings.TrimSpace(data)
		if data == "[DONE]" {
			if written == 0 {
				return errors.New("OpenRouter returned no text")
			}
			return nil
		}
		var e event
		if json.Unmarshal([]byte(data), &e) != nil || (e.Error != nil && string(e.Error) != "null") {
			return errors.New("OpenRouter stream failed")
		}
		for _, c := range e.Choices {
			if c.Finish == "error" {
				return errors.New("OpenRouter could not complete the answer")
			}
			if s := c.Delta.Content; s != "" {
				written += len(s)
				if written > 8<<20 {
					return errors.New("direct answer exceeds 8 MiB")
				}
				delta(s)
			}
		}
	}
	if err := lines.Err(); err != nil {
		return err
	}
	return errors.New("OpenRouter connection closed before the answer finished")
}
