package chats

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"
)

// UserShell goes through pi, in the bot's runner environment. It never
// runs a command in the server container or grants a model a new tool.
func (c *Chat) UserShell(ctx context.Context, command string) (json.RawMessage, error) {
	if c.Temp || strings.TrimSpace(command) == "" || len(command) > 16384 || strings.ContainsRune(command, 0) {
		return nil, errInvalid
	}
	if !c.commands.TryLock() {
		return nil, errBusy
	}
	defer c.commands.Unlock()
	bot, err := c.m.bots.Get(c.BotID)
	if err != nil {
		return nil, err
	}
	if slices.Contains(bot.DisabledTools, "bash") {
		return nil, errors.New("shell disabled for this bot")
	}
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	rpc, err := c.idle(ctx)
	if err != nil {
		return nil, err
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	res, err := rpc.Call(ctx, map[string]any{"type": "bash", "command": command, "excludeFromContext": true})
	if err != nil {
		if ctx.Err() != nil {
			_ = rpc.Send(map[string]any{"type": "abort_bash"})
		}
		return nil, err
	}
	return res.Data, nil
}
