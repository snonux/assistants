package direct

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"
)

// silenceLimit bounds the wait for the first and for every further piece
// of a reply. OpenRouter sends comments while a model is still thinking,
// so silence means a dead connection. The whole answer has no limit here:
// that is the caller's context (--timeout). A variable for the tests.
var silenceLimit = 2 * time.Minute

func send(ctx context.Context, key string, request map[string]any, delta func(string), reply *message) error {
	body, err := json.Marshal(request)
	if err != nil {
		return err
	}
	silent := fmt.Errorf("OpenRouter sent nothing for %s", silenceLimit)
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	timer := time.AfterFunc(silenceLimit, func() { cancel(silent) })
	defer timer.Stop()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://openrouter.ai/api/v1/chat/completions", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	httpClient := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := httpClient.Do(req)
	if err == nil {
		defer res.Body.Close()
		if res.StatusCode != http.StatusOK {
			return statusError(res.StatusCode)
		}
		err = streamReply(&heard{res.Body, timer}, delta, reply)
	}
	// The cancelled request reports only that it was cancelled.
	if err != nil && errors.Is(context.Cause(ctx), silent) {
		return silent
	}
	return err
}

// heard restarts the silence timer whenever something arrives.
type heard struct {
	io.Reader
	timer *time.Timer
}

func (h *heard) Read(p []byte) (int, error) {
	n, err := h.Reader.Read(p)
	if n > 0 {
		h.timer.Reset(silenceLimit)
	}
	return n, err
}

// refusal is a request that OpenRouter did not take.
type refusal struct {
	status int
	advice string
	first  bool // the first request of an answer, see toolsRefused
}

func (r *refusal) Error() string { return r.advice }

// statusError says what the user can do about a refused request. The
// words are our own: the body is the provider's and may quote the prompt.
func statusError(status int) error {
	var advice string
	switch {
	case status == http.StatusUnauthorized:
		advice = "the API key was refused. Check OPENROUTER_API_KEY or direct_key_cmd."
	case status == http.StatusPaymentRequired:
		advice = "not enough credit. Add credit to your OpenRouter account or raise the key's limit."
	case status == http.StatusForbidden:
		advice = "the request was refused, by moderation or by the limits of the API key."
	case status == http.StatusBadRequest || status == http.StatusNotFound || status == http.StatusRequestEntityTooLarge:
		advice = "the request or the model was not accepted. Check the model given with -m or direct_model, and that it supports tools when a laptop workspace is on. A long chat may exceed its limit: start over with /new."
	case status == http.StatusTooManyRequests:
		advice = "too many requests. Wait a moment and try again."
	case status >= 500:
		advice = "OpenRouter or the model's provider has a problem. Try again later or use another model."
	default:
		return &refusal{status: status, advice: fmt.Sprintf("OpenRouter returned HTTP %d", status)}
	}
	return &refusal{status: status, advice: fmt.Sprintf("OpenRouter: %s (HTTP %d)", advice, status)}
}
