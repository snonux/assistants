package replica

import (
	"context"
	"strconv"
	"time"

	"git.buetow.org/assistants/internal/journal"
)

// The peer retains the last confirmed count across outages and restarts.
// Review stays on the coordinator. No document text crosses in a notice.
func ConflictCount(j *journal.Journal, peer bool) (int, error) {
	var count int
	q := "SELECT count(*) FROM conflicts WHERE closed=0"
	if peer {
		q = "SELECT COALESCE(max(total),0) FROM peer_notice"
	}
	err := j.DB.QueryRow(q).Scan(&count)
	return count, err
}

func (n *Node) notify(_ context.Context, count int) error {
	if count < 0 || count > 2*maxItems {
		return ErrInvalid
	}
	_, err := n.j.DB.Exec("INSERT INTO peer_notice VALUES(1,?) ON CONFLICT(singleton) DO UPDATE SET total=excluded.total WHERE total<>excluded.total", count)
	return err
}

func (r *remote) notify(ctx context.Context, count int) error {
	var ok bool
	return r.call(ctx, "notice", Write{Key: strconv.Itoa(count)}, &ok)
}

// Send under the same lock as Run and Resolve so an earlier round cannot
// clear a newer warning. A lost notice is retried by the next pass.
func (s *Sync) publishCount(ctx context.Context) {
	peer, ok := s.Remote.(interface {
		notify(context.Context, int) error
	})
	if !ok {
		return
	}
	count, err := ConflictCount(s.Local.j, false)
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	_ = peer.notify(ctx, count)
}
