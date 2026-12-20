package chats

import (
	"time"

	"git.buetow.org/assistants/internal/bots"
	"git.buetow.org/assistants/internal/sessions"
)

// WithIdleSession excludes prompts while replacing a session. An idle pi
// caches its tree, so the next prompt must start with a fresh process.
func (m *Manager) WithIdleSession(bot, id string, write func() error) error {
	if !sessions.ValidID(id) {
		return sessions.ErrNotFound
	}
	c := m.get(bot, id, false)
	if !c.commands.TryLock() {
		return errBusy
	}
	defer c.commands.Unlock()
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.BotID != bot || c.Temp || c.gone || c.group {
		return sessions.ErrNotFound
	}
	if c.running || c.compacting || c.starting != nil || len(c.expecting) > 0 {
		return errBusy
	}
	rpc := c.rpc
	c.stopLocked()
	if rpc != nil {
		// Final events take c.mu too. Keep ensure from starting another pi.
		c.starting = make(chan struct{})
		c.mu.Unlock()
		var timeout bool
		select {
		case <-rpc.Done():
		case <-time.After(closeWait):
			timeout = true
		}
		c.mu.Lock()
		close(c.starting)
		c.starting = nil
		if timeout || c.gone {
			return errBusy
		}
	}
	if err := write(); err != nil {
		return err
	}
	c.epoch = bots.NewID()[:8]
	c.ring = nil
	c.seq, c.ringBytes = 0, 0
	for sub := range c.subs {
		delete(c.subs, sub)
		sub.Reason = "lagging"
		close(sub.C)
	}
	return nil
}
