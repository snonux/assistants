package chats

import (
	"crypto/rand"
	"encoding/hex"
	"slices"
)

// What the server's own tools (the browser, the vault) need of a chat:
// a ticket that names the chat's pi to the server, a way to put an
// event of the server's making on the chat's stream, and whether
// anybody could answer a question.

// The skills that go with the browser and the vault. They are not the
// user's to switch: a skill without its tool tells the model about
// something it does not have, and a tool without its skill is used
// worse. So the profile's switches decide, and these names in a
// profile's skill list mean nothing.
const (
	browseSkill = "browse"
	vaultSkill  = "vault"
)

// toolSkills is a profile's skill list with the two tool skills set by
// the switches.
func toolSkills(skills []string, browser, vault bool) []string {
	out := slices.DeleteFunc(slices.Clone(skills), func(s string) bool { return s == browseSkill || s == vaultSkill })
	if browser {
		out = append(out, browseSkill)
	}
	if vault {
		out = append(out, vaultSkill)
	}
	return out
}

// ticketFor returns the chat's ticket, making it at the first start of
// its pi. One ticket for the chat's life here: a pi that is restarted
// (idle, a profile edit) keeps calling with it.
func (m *Manager) ticketFor(c *Chat) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if c.ticket == "" {
		var b [16]byte
		_, _ = rand.Read(b[:])
		c.ticket = hex.EncodeToString(b[:])
		if m.tickets == nil {
			m.tickets = map[string]*Chat{}
		}
		m.tickets[c.ticket] = c
	}
	return c.ticket
}

// dropTicketLocked forgets a chat's ticket: the chat ended or was
// swept, and a call that still carries the ticket is nobody's.
func (m *Manager) dropTicketLocked(c *Chat) {
	if c != nil && c.ticket != "" {
		delete(m.tickets, c.ticket)
	}
}

// ByTicket returns the chat a ticket was made for, or nil. The ticket
// comes from the agent container, so this is the whole check of who is
// calling: an unknown one is refused, a known one is that chat and no
// other.
func (m *Manager) ByTicket(ticket string) *Chat {
	m.mu.Lock()
	defer m.mu.Unlock()
	if ticket == "" {
		return nil
	}
	return m.tickets[ticket]
}

// noteUID remembers the Linux user the runner started the chat's pi
// as, where the runner says (one user per bot). It also remembers that
// the runner has answered: with one user per bot, a ticket whose user
// is not known yet is not checked against a caller and is refused.
func (m *Manager) noteUID(c *Chat, proc Proc) {
	if p, ok := proc.(interface{ RunsAs() int }); ok {
		m.mu.Lock()
		c.uid, c.uidKnown = p.RunsAs(), true
		m.mu.Unlock()
	}
}

// TicketUser returns the Linux user of the pi a ticket was given to,
// whether the ticket exists, and whether the runner has told us the
// user yet. A ticket is a name, not a secret of the server; with one
// user per bot the kernel can say who presents it, and a ticket
// presented by another bot's user was taken, not given.
func (m *Manager) TicketUser(ticket string) (uid int, known, uidKnown bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if c := m.tickets[ticket]; c != nil && ticket != "" {
		return c.uid, true, c.uidKnown
	}
	return 0, false, false
}

// TicketUID returns the Linux user of the pi a ticket was given to, or
// 0 when the ticket is unknown or the runner named no user.
func (m *Manager) TicketUID(ticket string) int {
	uid, _, _ := m.TicketUser(ticket)
	return uid
}

// Note puts an event of the server's own making on the chat's stream.
// During a run it is kept for clients that reconnect, like pi's events.
func (c *Chat) Note(typ string, fields map[string]any) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.noteLocked(true, typ, fields)
}

// Unattended reports whether the run in flight was started by the
// server itself (a scheduled task): nobody is there to be asked.
func (c *Chat) Unattended() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.unattended
}
