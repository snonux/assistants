package chats

import (
	"context"
	"slices"
	"testing"
	"time"

	"git.buetow.org/assistants/internal/bots"
	"git.buetow.org/assistants/internal/runner"
)

// last is the newest spawn request.
func (s *fakeSpawner) last() *runner.Spawn {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.spawns[len(s.spawns)-1]
}

// A bot gets the browser, the vault and their skills only when its
// profile says so and the server has a browser; the two skill names in
// a profile's own list decide nothing.
func TestSpawnCarriesTheBrowserSwitches(t *testing.T) {
	m, _, bot := setup(t)
	bot.Skills = []string{"bots", "browse", "vault"}
	for _, c := range []struct {
		profile, server bool
		logins          []string
		browser, vault  bool
		skills          []string
	}{
		{false, true, []string{"a"}, false, false, []string{"bots"}},
		{true, false, []string{"a"}, false, false, []string{"bots"}},
		{true, true, nil, true, false, []string{"bots", "browse"}},
		{true, true, []string{"a"}, true, true, []string{"bots", "browse", "vault"}},
	} {
		bot.Browser, bot.Vault, m.Browser = c.profile, c.logins, c.server
		sp := m.profileSpawn(bot)
		if sp.Browser != c.browser || sp.Vault != c.vault || !slices.Equal(sp.Skills, c.skills) {
			t.Errorf("profile %v, server %v, logins %v: browser %v vault %v skills %v", c.profile, c.server, c.logins, sp.Browser, sp.Vault, sp.Skills)
		}
	}
}

// The ticket names one chat for as long as the chat is known here and
// dies with the chat. Every chat's pi gets one (the bots skill's calls
// carry it too); the browser comes only with the bot's switch.
func TestTicket(t *testing.T) {
	m, sp, bot := setup(t)
	var ended []string
	m.OnEnd = func(id string) { ended = append(ended, id) }
	plain, _ := m.Create(bot.ID)
	if _, err := plain.Prompt(context.Background(), "hi", nil, false); err != nil {
		t.Fatal(err)
	}
	if got := sp.last().Ticket; len(got) != 32 || sp.last().Browser {
		t.Fatalf("a bot without the browser: ticket %q, browser %v", got, sp.last().Browser)
	}
	m.Browser = true
	if _, err := m.bots.Update(bot.ID, func(b *bots.Bot) { b.Browser = true }); err != nil {
		t.Fatal(err)
	}
	c, _ := m.Create(bot.ID)
	other, _ := m.Create(bot.ID)
	if _, err := c.Prompt(context.Background(), "hi", nil, false); err != nil {
		t.Fatal(err)
	}
	ticket := sp.last().Ticket
	if len(ticket) != 32 || m.ByTicket(ticket) != c || m.ticketFor(c) != ticket || m.ticketFor(other) == ticket {
		t.Fatalf("ticket %q names %v", ticket, m.ByTicket(ticket))
	}
	if m.ByTicket("") != nil || m.ByTicket(c.ID) != nil || m.ByTicket(ticket[:31]+"x") != nil {
		t.Error("something that is no ticket named a chat")
	}
	m.Close(c.ID)
	m.Close("a-chat-that-is-not-live")
	if m.ByTicket(ticket) != nil {
		t.Error("the ticket outlived its chat")
	}
	if !slices.Equal(ended, []string{c.ID, "a-chat-that-is-not-live"}) {
		t.Errorf("OnEnd heard %v", ended)
	}
}

// A run the server started itself is unattended until it is over; what
// a person writes afterwards is not.
func TestUnattended(t *testing.T) {
	m, _, bot := setup(t)
	seen := make(chan bool, 1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = m.RunOnce(context.Background(), bot.ID, "task", "hold", "", "", func(id string) {
			go func() {
				c := m.get(bot.ID, id, false)
				for i := 0; i < 200 && !c.Unattended(); i++ {
					time.Sleep(5 * time.Millisecond)
				}
				seen <- c.Unattended()
				_, _ = c.Prompt(context.Background(), "release", nil, false)
			}()
		})
	}()
	if !<-seen {
		t.Error("a scheduled run did not count as unattended")
	}
	<-done
	for _, c := range m.snapshot() {
		if c.Unattended() {
			t.Error("the chat is still unattended after its run")
		}
		if _, err := c.Prompt(context.Background(), "hold", nil, false); err != nil {
			t.Fatal(err)
		}
		if c.Unattended() {
			t.Error("a person's message counts as unattended")
		}
	}
}

// The caller check needs the user and the fact that the runner has
// named it. Before that (pi is starting) the ticket exists but names
// nobody yet; with one user per bot the route refuses it.
func TestTicketUser(t *testing.T) {
	m, sp, bot := setup(t)
	c, _ := m.Create(bot.ID)
	if _, err := c.Prompt(context.Background(), "hi", nil, false); err != nil {
		t.Fatal(err)
	}
	ticket := sp.last().Ticket
	uid, known, uidKnown := m.TicketUser(ticket)
	if uid != 0 || !known || uidKnown {
		t.Fatalf("before the runner names the user: uid %d known %v uidKnown %v", uid, known, uidKnown)
	}
	m.mu.Lock()
	c.uid, c.uidKnown = 20001, true
	m.mu.Unlock()
	if uid, known, uidKnown := m.TicketUser(ticket); uid != 20001 || !known || !uidKnown {
		t.Fatalf("after: uid %d known %v uidKnown %v", uid, known, uidKnown)
	}
	if _, known, _ := m.TicketUser("nope"); known {
		t.Error("an unknown ticket is known")
	}
}
