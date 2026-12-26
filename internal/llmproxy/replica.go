package llmproxy

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"time"
)

// Each host owns one counter. Never echo the combined totals back into
// a local counter, or spend will double on every round.
func (p *Proxy) combinedLocked() Usage {
	u := p.usage
	if p.peer.Day == u.Day {
		u.Requests += p.peer.Requests
		u.Tokens += p.peer.Tokens
		u.Images += p.peer.Images
		u.CostUSD += p.peer.CostUSD
	}
	return u
}

func (p *Proxy) EnablePeerUsage() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	data, err := os.ReadFile(p.stateFile + ".peer")
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return json.Unmarshal(data, &p.peer)
}

func (p *Proxy) ReplicateUsage(local bool, old, next []byte) ([]byte, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.rollLocked()
	if local {
		if next != nil {
			return nil, errors.New("local counter is read only")
		}
		return json.Marshal(p.usage)
	}
	var prior []byte
	if p.peer.Day != "" {
		prior, _ = json.Marshal(p.peer)
	}
	if next == nil {
		return prior, nil
	}
	var u Usage
	if !bytes.Equal(old, prior) || json.Unmarshal(next, &u) != nil || u.Requests < 0 || u.Images < 0 || u.Tokens < 0 || u.CostUSD < 0 {
		return nil, errors.New("invalid peer usage")
	}
	if _, err := time.Parse(time.DateOnly, u.Day); err != nil {
		return nil, err
	}
	file := p.stateFile + ".peer"
	if err := os.WriteFile(file+".tmp", next, 0600); err != nil {
		return nil, err
	}
	if err := os.Rename(file+".tmp", file); err != nil {
		return nil, err
	}
	p.peer = u
	return next, nil
}
