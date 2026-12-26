package replica

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"git.buetow.org/assistants/internal/journal"
)

type Conflict struct {
	ID       string `json:"id"`
	Key      string `json:"key"`
	Left     Head   `json:"local"`
	Right    Head   `json:"remote"`
	Proposal string `json:"proposal,omitempty"`
}

type Status struct {
	ConflictCount int        `json:"conflict_count"`
	Role          string     `json:"role"`
	Origin        string     `json:"origin"`
	Peer          string     `json:"peer,omitempty"`
	LastContact   time.Time  `json:"last_contact"`
	LastSync      time.Time  `json:"last_sync"`
	Sent          int        `json:"sent"`
	Received      int        `json:"received"`
	Deferred      int        `json:"deferred"`
	Running       bool       `json:"running"`
	Offline       bool       `json:"offline"`
	Conflicts     []Conflict `json:"conflicts"`
}

type Review func(context.Context, string, []byte, []byte, []byte) (string, error)

type Sync struct {
	Local  *Node
	Remote Endpoint
	Review Review
	Auto   Review
	mu     sync.Mutex
	state  sync.RWMutex
	status Status
}

func (s *Sync) Status() (Status, error) {
	s.state.RLock()
	st := s.status
	s.state.RUnlock()
	st.Role = "coordinator"
	st.Origin = s.Local.j.Origin
	count, err := ConflictCount(s.Local.j, false)
	if err != nil {
		return st, err
	}
	st.ConflictCount = count
	rows, err := s.Local.j.DB.Query("SELECT id,name,local,remote,proposal FROM conflicts WHERE closed=0 ORDER BY name LIMIT 101")
	if err != nil {
		return st, err
	}
	defer rows.Close()
	st.Conflicts = []Conflict{}
	for rows.Next() {
		var c Conflict
		var left, right []byte
		if err = rows.Scan(&c.ID, &c.Key, &left, &right, &c.Proposal); err != nil {
			return st, err
		}
		if json.Unmarshal(left, &c.Left) != nil || json.Unmarshal(right, &c.Right) != nil {
			return st, ErrInvalid
		}
		st.Conflicts = append(st.Conflicts, c)
	}
	return st, rows.Err()
}

func (s *Sync) Run(ctx context.Context) error {
	if !s.mu.TryLock() {
		return ErrChanged
	}
	defer s.mu.Unlock()
	s.state.Lock()
	s.status.Running = true
	st := s.status
	s.state.Unlock()
	st.Sent, st.Received, st.Deferred = 0, 0, 0
	err := s.round(ctx, &st)
	if err == nil {
		s.publishCount(ctx)
	}
	st.Running, st.Offline = false, err != nil
	if err == nil && st.Deferred == 0 {
		st.LastSync = time.Now().UTC()
	}
	s.state.Lock()
	s.status = st
	s.state.Unlock()
	return err
}

func (s *Sync) round(ctx context.Context, st *Status) error {
	a, err := s.Local.List(ctx)
	if err != nil {
		return err
	}
	b, err := s.Remote.List(ctx)
	if err != nil {
		return err
	}
	if a.Full != b.Full {
		return ErrInvalid
	}
	if err = s.Local.pair(b.Origin); err != nil {
		return err
	}
	if a.Full {
		if err = s.exchangeActivity(ctx, b.Origin); err != nil {
			return err
		}
	}
	st.Peer, st.LastContact = b.Origin, time.Now().UTC()
	keys := maps.Clone(a.Items)
	maps.Copy(keys, b.Items)
	for k := range a.Deferred {
		delete(keys, k)
		st.Deferred++
	}
	for k := range b.Deferred {
		delete(keys, k)
		if !a.Deferred[k] {
			st.Deferred++
		}
	}
	names := slices.Sorted(maps.Keys(keys))
	// A chat becomes visible after its profile and uploads.
	slices.SortStableFunc(names, func(x, y string) int { return priority(x) - priority(y) })
	for _, k := range names {
		if err = ctx.Err(); err != nil {
			return err
		}
		x, y := a.Items[k], b.Items[k]
		if !valid(x, a.Origin, b.Origin) || !valid(y, a.Origin, b.Origin) {
			return ErrInvalid
		}
		if err = s.reconcile(ctx, st, k, x, y); err != nil {
			if errors.Is(err, ErrOffline) {
				return err
			}
			st.Deferred++
		}
	}
	return nil
}

func priority(k string) int {
	switch {
	case strings.HasPrefix(k, "profile/"):
		return 0
	case strings.HasPrefix(k, "upload/"), k == "state/vault":
		return 1
	}
	return 2
}

func valid(h Head, a, b string) bool {
	for id, count := range h.Clock {
		if id != a && id != b || count == 0 {
			return false
		}
	}
	return true
}

func (s *Sync) reconcile(ctx context.Context, st *Status, k string, a, b Head) error {
	switch {
	case a.equal(b):
	case a.Hash == b.Hash:
		// Independent imports of the same bytes have different ancestors.
		next := a
		next.Clock = join(a.Clock, b.Clock)
		for _, side := range []struct {
			endpoint Endpoint
			old      Head
		}{{s.Local, a}, {s.Remote, b}} {
			if side.old.equal(next) {
				continue
			}
			data, err := side.endpoint.Fetch(ctx, k, side.old)
			if err != nil {
				return err
			}
			if err = side.endpoint.Apply(ctx, Write{k, side.old, next, data}); err != nil {
				return err
			}
		}
	case a.Hash == "" && len(a.Clock) > 0 || b.Hash == "" && len(b.Clock) > 0:
		// A missing file might be an operator restore or a disconnected disk.
		// Never infer permission to erase a peer's copy.
		return s.conflict(ctx, k, a, b)
	case a.Clock.covers(b.Clock) && !b.Clock.covers(a.Clock):
		if err := transfer(ctx, k, s.Local, a, s.Remote, b); err != nil {
			return err
		}
		st.Sent++
	case b.Clock.covers(a.Clock) && !a.Clock.covers(b.Clock):
		if err := transfer(ctx, k, s.Remote, b, s.Local, a); err != nil {
			return err
		}
		a = b
		st.Received++
	default:
		return s.conflict(ctx, k, a, b)
	}
	if err := s.remember(ctx, k, a.Hash); err != nil {
		return err
	}
	_, err := s.Local.j.DB.Exec("UPDATE conflicts SET closed=1 WHERE name=? AND closed=0", k)
	return err
}

func transfer(ctx context.Context, k string, src Endpoint, from Head, dst Endpoint, to Head) error {
	data, err := src.Fetch(ctx, k, from)
	if err != nil {
		return err
	}
	if Hash(data) != from.Hash {
		return ErrInvalid
	}
	return dst.Apply(ctx, Write{k, to, from, data})
}

func (s *Sync) conflict(ctx context.Context, k string, a, b Head) error {
	left, _ := json.Marshal(a)
	right, _ := json.Marshal(b)
	id := Hash([]byte(k + "\n" + string(left) + "\n" + string(right)))
	db := s.Local.j.DB
	var known bool
	if err := db.QueryRow("SELECT EXISTS(SELECT 1 FROM conflicts WHERE id=?)", id).Scan(&known); err != nil {
		return err
	}
	if known {
		if s.Auto != nil && eligible(k) {
			return s.automatic(ctx, k, id)
		}
		return nil
	}
	x, err := s.Local.Fetch(ctx, k, a)
	if err != nil {
		return err
	}
	y, err := s.Remote.Fetch(ctx, k, b)
	if err != nil {
		return err
	}
	if Hash(y) != b.Hash {
		return ErrInvalid
	}
	// Archive at detection. Either installation may change again before review.
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.Exec("INSERT INTO originals VALUES(?,?,?,'')", id, x, y); err != nil {
		return err
	}
	if _, err = tx.Exec("INSERT INTO conflicts(id,name,local,remote) VALUES(?,?,?,?)", id, k, left, right); err != nil {
		return err
	}
	if _, err = tx.Exec("UPDATE conflicts SET closed=1 WHERE name=? AND id<>? AND closed=0", k, id); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	s.Local.j.Record(journal.Event{Kind: "sync.conflict"})
	if x != nil && y != nil {
		if f, ok := s.Local.files.(interface {
			Merge(string, []byte, []byte, []byte, bool) ([]byte, error)
		}); ok {
			first := len(a.Clock) == 1 && len(b.Clock) == 1 && a.Clock[s.Local.j.Origin] == 1 && b.Clock[s.Local.j.Origin] == 0 && !a.Clock.covers(b.Clock)
			var base []byte
			if k == "state/vault" {
				if err = db.QueryRow("SELECT data FROM bases WHERE name=?", k).Scan(&base); err != nil && !errors.Is(err, sql.ErrNoRows) {
					return err
				}
			}
			merged, err := f.Merge(k, base, x, y, first)
			if err != nil {
				return err
			}
			if merged != nil {
				return s.finish(ctx, Conflict{ID: id, Key: k, Left: a, Right: b}, merged)
			}
		}
	}
	if s.Auto != nil && eligible(k) {
		s.publishCount(ctx)
		return s.review(ctx, k, id, x, y, s.Auto)
	}
	if s.Review == nil || x == nil || y == nil || !eligible(k) {
		return nil
	}
	s.publishCount(ctx)
	return s.review(ctx, k, id, x, y, s.Review)
}

func (s *Sync) review(ctx context.Context, k, id string, x, y []byte, ask Review) error {
	db := s.Local.j.DB
	// A bot can cause repeated edits. Reserve a bounded number of provider calls
	// across restarts, including failed attempts.
	res, err := db.Exec("INSERT INTO review_budget VALUES(?,1) ON CONFLICT(day) DO UPDATE SET attempts=attempts+1 WHERE attempts<10", time.Now().UTC().Format(time.DateOnly))
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		s.Local.j.Record(journal.Event{Kind: "sync.review_limit"})
		return nil
	}
	var base []byte
	if err = db.QueryRow("SELECT data FROM bases WHERE name=?", k).Scan(&base); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	proposal, err := ask(ctx, k, base, x, y)
	if err != nil || len(proposal) > 16384 {
		s.Local.j.Record(journal.Event{Kind: "sync.review_failed"})
		return nil
	}
	if s.Auto != nil {
		return s.choose(ctx, id, proposal, x != nil, y != nil)
	}
	_, err = db.Exec("UPDATE conflicts SET proposal=? WHERE id=?", proposal, id)
	return err
}

// Keep the agreed text or authenticated vault envelope. Session histories already carry
// their common prefix and uploads never go to a reviewer.
func (s *Sync) remember(ctx context.Context, k, hash string) error {
	if k != "state/vault" && !strings.HasPrefix(k, "memory/") && !strings.HasPrefix(k, "profile/") {
		return nil
	}
	db := s.Local.j.DB
	if hash == "" {
		_, err := db.Exec("DELETE FROM bases WHERE name=?", k)
		return err
	}
	var old string
	err := db.QueryRow("SELECT hash FROM bases WHERE name=?", k).Scan(&old)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if old == hash {
		return nil
	}
	head, err := s.Local.head("heads", k)
	if err != nil {
		return err
	}
	if head.Hash != hash {
		return ErrChanged
	}
	data, err := s.Local.Fetch(ctx, k, head)
	if err != nil {
		return err
	}
	_, err = db.Exec("INSERT OR REPLACE INTO bases VALUES(?,?,?)", k, hash, data)
	return err
}
