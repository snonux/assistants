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
// clientID is the caller's own name for the command, "" for none: the
// other clients are shown the result, and the caller knows it by the id.
func (c *Chat) UserShell(ctx context.Context, clientID, command string) (json.RawMessage, error) {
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
	c.holdForShell(true)
	defer c.holdForShell(false)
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
		c.showShell(clientID, command, json.RawMessage(`{"output":"","cancelled":true}`))
		return nil, err
	}
	c.showShell(clientID, command, res.Data)
	return res.Data, nil
}

// showShell tells the chat's clients what pi has recorded, in the shape
// it has in the history: pi sends no event for a command of the user.
// Also for one that was cut off, since it is what ends the "Waking up…"
// that starting pi for it has put on their screens: no run follows.
func (c *Chat) showShell(clientID, command string, result json.RawMessage) {
	message := map[string]any{}
	if json.Unmarshal(result, &message) != nil {
		return
	}
	message["role"], message["command"] = "bashExecution", command
	c.mu.Lock()
	defer c.mu.Unlock()
	c.noteLocked(false, "user_shell", map[string]any{"client_id": clientID, "message": message})
}

// holdForShell keeps pi from being stopped as idle while a command runs in
// it. Set before pi is started, so that there is no moment in between.
func (c *Chat) holdForShell(on bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.shell = on
	if !on {
		c.releasedLocked()
	}
}
