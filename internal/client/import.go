package client

import (
	"context"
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
	err := c.jsonContext(ctx, "POST", chatPath(bot, "import"), x, &ack)
	return ack, err
}
