package replica

import (
	"context"
	"encoding/json"

	"git.buetow.org/assistants/internal/journal"
)

type exchange struct {
	After  int64
	Events []journal.Event
}
type activityPeer interface {
	activity(context.Context, string, exchange) (exchange, error)
}

func (r *remote) activity(ctx context.Context, _ string, in exchange) (exchange, error) {
	data, err := json.Marshal(in)
	if err != nil {
		return exchange{}, err
	}
	var out exchange
	err = r.call(ctx, "activity", Write{Data: data}, &out)
	return out, err
}
func (n *Node) activity(ctx context.Context, origin string, in exchange) (exchange, error) {
	var out exchange
	f, ok := n.files.(interface{ Full() bool })
	if !ok || !f.Full() || in.After < 0 {
		return out, ErrInvalid
	}
	if err := n.j.Receive(origin, in.Events); err != nil {
		return out, err
	}
	var err error
	if out.After, err = n.j.Cursor(origin); err != nil {
		return out, err
	}
	out.Events, err = n.j.Outgoing(in.After)
	return out, err
}

// Ask for the peer's durable watermark before sending anything. Each
// side exports only its own entries, including after a lost response.
func (s *Sync) exchangeActivity(ctx context.Context, peer string) error {
	remote, ok := s.Remote.(activityPeer)
	if !ok {
		return ErrInvalid
	}
	j := s.Local.j
	var in exchange
	var err error
	if in.After, err = j.Cursor(peer); err != nil {
		return err
	}
	for {
		if err = ctx.Err(); err != nil {
			return err
		}
		out, err := remote.activity(ctx, j.Origin, in)
		if err != nil {
			return err
		}
		if err = j.Receive(peer, out.Events); err != nil {
			return err
		}
		if in.After, err = j.Cursor(peer); err != nil {
			return err
		}
		if in.Events, err = j.Outgoing(out.After); err != nil {
			return err
		}
		if len(in.Events) == 0 && len(out.Events) < journal.Page {
			return nil
		}
	}
}
