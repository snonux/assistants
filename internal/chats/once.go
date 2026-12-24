package chats

import (
	"errors"
	"slices"
)

// stopped is the disposition of a prompt that was taken and then
// cancelled before the assistant read it. It never leaves the package:
// whoever sends the prompt again gets errStopped.
const stopped = "stopped"

// ack remembers how a prompt was taken, by the id its client gave it.
// done is closed once the outcome is known.
type ack struct {
	id          string
	disposition string
	recalled    bool // the outcome changed while it was being noted, to disposition
	done        chan struct{}
}

// maxAcks is how many prompt ids a chat remembers.
const maxAcks = 64

// Once delivers a prompt with the given client id at most once. A
// client that lost its connection before the ack resends the prompt
// with the same id, possibly while the first copy is still on its way
// (pi may take seconds to start): the resend waits for that delivery
// and gets its outcome instead of running the message a second time.
// A delivery that failed is forgotten, so a resend tries again. A
// delivery that worked is also written to the manager's AckLog, so the
// promise holds across a restart.
func (c *Chat) Once(clientID string, deliver func() (string, error)) (string, error) {
	if clientID == "" {
		return deliver()
	}
	mine, known, err := c.firstCopy(clientID)
	if mine == nil {
		return known, err
	}
	disposition, err := c.noteAck(mine, deliver)
	if err == nil && !c.Temp {
		c.m.Acks.flush() // before the caller acknowledges: the id must outlive a crash
	}
	return disposition, err
}

// firstCopy claims an id, or answers what became of its first copy.
func (c *Chat) firstCopy(clientID string) (*ack, string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if i := slices.IndexFunc(c.acks, func(a *ack) bool { return a.id == clientID }); i >= 0 {
		a := c.acks[i]
		c.mu.Unlock()
		<-a.done
		c.mu.Lock() // a stop may still change it
		if a.disposition == "" {
			return nil, "", errors.New("the first copy of this message failed; send it again")
		}
		return outcome(a.disposition)
	}
	// Not in memory: the server may have restarted, or the chat was
	// dropped while idle, since the first copy (see AckLog). Not for a
	// temporary chat: it is neither dropped nor does it outlive the
	// server, and nothing of it is written to a volume that is kept.
	if d, ok := c.m.Acks.seenBefore(c.ID, clientID); ok && !c.Temp {
		return outcome(d)
	}
	a := &ack{id: clientID, done: make(chan struct{})}
	c.acks = append(c.acks, a)
	if len(c.acks) > maxAcks {
		c.acks = c.acks[len(c.acks)-maxAcks:]
	}
	return a, "", nil
}

func outcome(disposition string) (*ack, string, error) {
	if disposition == stopped {
		return nil, "", errStopped
	}
	return nil, disposition, nil
}

// noteAck delivers, records the outcome and wakes the resends.
func (c *Chat) noteAck(mine *ack, deliver func() (string, error)) (string, error) {
	disposition, err := deliver()
	c.mu.Lock()
	defer c.mu.Unlock()
	defer close(mine.done)
	if err == nil && mine.recalled {
		// pi died, or somebody pressed stop, in the moment since.
		if mine.disposition == "" {
			return "", errLost
		}
		return "", errStopped
	}
	if err != nil {
		c.acks = slices.DeleteFunc(c.acks, func(a *ack) bool { return a == mine })
		return disposition, err
	}
	mine.disposition = disposition
	if !c.Temp {
		c.m.Acks.record(c.ID, mine.id, disposition)
	}
	return disposition, nil
}

// recallLocked changes the outcome of prompts that were taken and will
// not be read: to a disposition, or to "" for ids that are to be as if
// they had never come. A prompt pi has not answered yet is left alone:
// its delivery fails by itself.
func (c *Chat) recallLocked(prompts []*expected, disposition string) {
	defer func() {
		if len(prompts) > 0 && !c.Temp {
			go c.m.Acks.flush() // not here: the chat is locked
		}
	}()
	for _, p := range prompts {
		if p.id == "" || !p.returned {
			continue
		}
		if i := slices.IndexFunc(c.acks, func(a *ack) bool { return a.id == p.id }); i >= 0 {
			c.acks[i].recalled, c.acks[i].disposition = true, disposition
			if disposition == "" {
				c.acks = slices.Delete(c.acks, i, i+1)
			}
		}
		if c.Temp {
			continue
		}
		if disposition == "" {
			c.m.Acks.forget(c.ID, p.id)
		} else {
			c.m.Acks.record(c.ID, p.id, disposition)
		}
	}
}
