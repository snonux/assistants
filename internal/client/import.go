package client

import (
	"bytes"
	"context"
	"encoding/json"
	"time"
)

// Exchange is a completed user and assistant pair. Retrying an import
// uses the same ID, even when the previous HTTP response was lost.
type Exchange struct {
	ID          string    `json:"id"`
	Chat        string    `json:"chat,omitempty"`
	Base        string    `json:"base,omitempty"`
	Resolution  string    `json:"resolution,omitempty"`
	Expected    string    `json:"expected,omitempty"`
	Prompt      string    `json:"prompt"`
	Answer      string    `json:"answer"`
	Model       string    `json:"model"`
	Sent        time.Time `json:"sent"`
	Finished    time.Time `json:"finished"`
	Attachments []string  `json:"attachments,omitempty"`
}

type ImportReceipt struct {
	Chat     string `json:"chat"`
	Revision string `json:"revision"`
}

func (c *Client) Import(ctx context.Context, bot string, x Exchange) (ImportReceipt, error) {
	var ack ImportReceipt
	body, err := json.Marshal(x)
	if err != nil {
		return ack, err
	}
	err = c.doContext(ctx, "POST", chatPath(bot, "import"), bytes.NewReader(body), "application/json", &ack)
	return ack, err
}
