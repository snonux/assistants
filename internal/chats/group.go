package chats

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"git.buetow.org/assistants/internal/sessions"
)

// GroupReply asks the selected bot's model once using a private scratch
// chat. The caller supplies the room's prompt and owns the shared history.
func (m *Manager) GroupReply(ctx context.Context, botID, prompt string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	c, err := m.createTemp(botID, true)
	if err != nil {
		return "", err
	}
	defer m.Close(c.ID)
	if _, err := c.Prompt(ctx, "Group chat\n\n"+prompt, nil, false); err != nil {
		return "", err
	}
	if err := c.Wait(ctx); err != nil {
		return "", err
	}
	sess, err := m.ReadTemp(c)
	if err != nil {
		return "", err
	}
	return groupAnswer(sess)
}

func groupAnswer(sess *sessions.Session) (string, error) {
	for i := len(sess.Entries) - 1; i >= 0; i-- {
		row := sess.Entries[i]
		if row.Type != "message" || sessions.Role(row.Message) != "assistant" {
			continue
		}
		var reply struct {
			StopReason   string `json:"stopReason"`
			ErrorMessage string `json:"errorMessage"`
		}
		if err := json.Unmarshal(row.Message, &reply); err != nil {
			break
		}
		switch reply.StopReason {
		case "error", "aborted", "toolUse":
			return "", fmt.Errorf("the assistant's group reply did not complete (%s) %.200s", reply.StopReason, reply.ErrorMessage)
		}
		if text := strings.TrimSpace(sessions.Text(row.Message)); text != "" {
			return text, nil
		}
		break
	}
	return "", errors.New("the assistant gave no group reply")
}
