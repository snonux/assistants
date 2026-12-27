// Package replica reconciles two independent installations. The journal
// remembers observed revisions even when the corresponding file is gone.
package replica

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"sync"
	"time"

	"git.buetow.org/assistants/internal/journal"
)

var (
	ErrChanged = errors.New("revision changed or busy")
	ErrInvalid = errors.New("invalid replica object")
	ErrOffline = errors.New("replica unavailable")
)

const MaxObject = 32 << 20
const maxItems = 50000

// Dataset accepts logical keys only. An inventory that cannot be made must
// fail; one object that cannot be read is an error of its Read, never an
// absent value: absence is recorded as a deletion. An absent value is nil,
// distinct from an existing empty file.
type Dataset interface {
	Inventory() (Inventory, error)
	Read(string) ([]byte, error)
	Replace(key, expected string, data []byte) error
}

// Inventory may supply a reader that reuses directory listings for this
// pass only. Fetch and Apply always use the dataset's current view.
type Inventory struct {
	Keys []string
	Read func(string) ([]byte, error)
}

type Clock map[string]uint64

func (c Clock) covers(other Clock) bool {
	for id, n := range other {
		if c[id] < n {
			return false
		}
	}
	return true
}

func join(a, b Clock) Clock {
	out := Clock{}
	maps.Copy(out, a)
	for id, n := range b {
		out[id] = max(out[id], n)
	}
	return out
}

type Head struct {
	Hash    string    `json:"hash"`
	Clock   Clock     `json:"clock"`
	Changed time.Time `json:"changed_at"`
}

func (h Head) equal(b Head) bool { return h.Hash == b.Hash && maps.Equal(h.Clock, b.Clock) }
func Hash(data []byte) string {
	if data == nil {
		return ""
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

type Manifest struct {
	Full     bool            `json:"full,omitempty"`
	Deferred map[string]bool `json:"deferred,omitempty"`
	Origin   string          `json:"origin"`
	Items    map[string]Head `json:"items"`
}
type Write struct {
	Key  string `json:"key"`
	Old  Head   `json:"old"`
	Next Head   `json:"next"`
	Data []byte `json:"data"`
}
type Endpoint interface {
	List(context.Context) (Manifest, error)
	Fetch(context.Context, string, Head) ([]byte, error)
	Apply(context.Context, Write) error
}

type Node struct {
	Mail, Schedules *Relay
	j               *journal.Journal
	files           Dataset
	mu              sync.Mutex
}

const schema = `
CREATE TABLE IF NOT EXISTS heads(name TEXT PRIMARY KEY, head BLOB NOT NULL);
CREATE TABLE IF NOT EXISTS pending(name TEXT PRIMARY KEY, head BLOB NOT NULL);
CREATE TABLE IF NOT EXISTS peer_notice(singleton INTEGER PRIMARY KEY CHECK(singleton=1),total INTEGER NOT NULL);
CREATE TABLE IF NOT EXISTS peer(singleton INTEGER PRIMARY KEY CHECK(singleton=1), id TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS review_budget(day TEXT PRIMARY KEY, attempts INTEGER NOT NULL);
CREATE TABLE IF NOT EXISTS bases(name TEXT PRIMARY KEY, hash TEXT NOT NULL, data BLOB);
CREATE TABLE IF NOT EXISTS originals(id TEXT PRIMARY KEY, local BLOB, remote BLOB, resolved TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS conflicts(id TEXT PRIMARY KEY, name TEXT NOT NULL, local BLOB, remote BLOB, proposal TEXT NOT NULL DEFAULT '', closed INTEGER NOT NULL DEFAULT 0);
CREATE INDEX IF NOT EXISTS open_conflicts ON conflicts(closed,name);
`

func New(j *journal.Journal, files Dataset) (*Node, error) {
	if _, err := j.DB.Exec(schema); err != nil {
		return nil, err
	}
	return &Node{j: j, files: files}, nil
}

func (n *Node) pair(id string) error {
	if id == "" || id == n.j.Origin {
		return ErrInvalid
	}
	if _, err := n.j.DB.Exec("INSERT OR IGNORE INTO peer VALUES(1,?)", id); err != nil {
		return err
	}
	var known string
	if err := n.j.DB.QueryRow("SELECT id FROM peer").Scan(&known); err != nil {
		return err
	}
	if id != known {
		return ErrInvalid
	}
	return nil
}

func (n *Node) List(ctx context.Context) (Manifest, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	out := Manifest{Deferred: map[string]bool{}, Origin: n.j.Origin, Items: map[string]Head{}}
	if f, ok := n.files.(interface{ Full() bool }); ok {
		out.Full = f.Full()
	}
	inv, err := n.files.Inventory()
	if err != nil {
		return out, err
	}
	if inv.Read == nil {
		inv.Read = n.files.Read
	}
	// Include previously seen keys. Read each again before recording a
	// tombstone, even when it disappeared between directory listings.
	rows, err := n.j.DB.Query("SELECT name FROM heads UNION SELECT name FROM pending")
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var k string
		if err = rows.Scan(&k); err != nil {
			rows.Close()
			return out, err
		}
		inv.Keys = append(inv.Keys, k)
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return out, err
	}
	for _, k := range inv.Keys {
		if err = ctx.Err(); err != nil {
			return out, err
		}
		if _, ok := out.Items[k]; ok || out.Deferred[k] {
			continue
		}
		if len(out.Items)+len(out.Deferred) >= maxItems {
			return out, ErrInvalid
		}
		h, _, err := n.observe(k, inv.Read)
		if errors.Is(err, ErrInvalid) || errors.Is(err, ErrChanged) {
			out.Deferred[k] = true
			continue
		}
		if err != nil {
			return out, err
		}
		if len(h.Clock) > 0 {
			out.Items[k] = h
		}
	}
	return out, nil
}

func (n *Node) head(table, k string) (Head, error) {
	var h Head
	var data []byte
	err := n.j.DB.QueryRow("SELECT head FROM "+table+" WHERE name=?", k).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return h, nil
	}
	if err != nil {
		return h, err
	}
	err = json.Unmarshal(data, &h)
	return h, err
}

// A crash between the runner's rename and the SQLite commit leaves a
// pending revision. Adopt it only if its bytes are actually on disk.
func (n *Node) observe(k string, read func(string) ([]byte, error)) (Head, []byte, error) {
	old, err := n.head("heads", k)
	if err != nil {
		return old, nil, err
	}
	pending, err := n.head("pending", k)
	if err != nil {
		return old, nil, err
	}
	data, err := read(k)
	if err != nil {
		return old, nil, unreadable(err)
	}
	hash := Hash(data)
	if pending.Clock != nil && pending.Hash == hash {
		return pending, data, n.commit(k, pending)
	}
	if pending.Clock != nil {
		if _, err = n.j.DB.Exec("DELETE FROM pending WHERE name=?", k); err != nil {
			return old, nil, err
		}
	}
	if old.Hash == hash {
		return old, data, nil
	}
	h := Head{Hash: hash, Clock: join(old.Clock, nil), Changed: time.Now().UTC()}
	h.Clock[n.j.Origin]++
	return h, data, n.commit(k, h)
}

// unreadable makes the error of one object ErrInvalid, unless it is only
// busy: List defers such an object and goes on. The bots own most of the
// files, and one they keep private must not end the replication of all.
func unreadable(err error) error {
	if errors.Is(err, ErrChanged) || errors.Is(err, ErrInvalid) {
		return err
	}
	return errors.Join(ErrInvalid, err)
}

func (n *Node) commit(k string, h Head) error {
	tx, err := n.j.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	b, err := json.Marshal(h)
	if err != nil {
		return err
	}
	if _, err = tx.Exec("INSERT OR REPLACE INTO heads VALUES(?,?)", k, b); err != nil {
		return err
	}
	if _, err = tx.Exec("DELETE FROM pending WHERE name=?", k); err != nil {
		return err
	}
	return tx.Commit()
}

func (n *Node) Fetch(ctx context.Context, k string, want Head) ([]byte, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	h, data, err := n.observe(k, n.files.Read)
	if err != nil {
		return nil, err
	}
	if !h.equal(want) {
		return nil, ErrChanged
	}
	return data, ctx.Err()
}

func (n *Node) Apply(ctx context.Context, w Write) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if len(w.Data) > MaxObject || Hash(w.Data) != w.Next.Hash || len(w.Next.Clock) > 2 ||
		len(w.Next.Clock) == 0 || !w.Next.Clock.covers(w.Old.Clock) || w.Next.Changed.IsZero() {
		return ErrInvalid
	}
	h, _, err := n.observe(w.Key, n.files.Read)
	if err != nil {
		return err
	}
	if h.equal(w.Next) {
		return nil
	}
	if !h.equal(w.Old) || maps.Equal(h.Clock, w.Next.Clock) {
		return ErrChanged
	}
	if h.Hash != w.Next.Hash {
		raw, err := json.Marshal(w.Next)
		if err != nil {
			return err
		}
		if _, err = n.j.DB.Exec("INSERT OR REPLACE INTO pending VALUES(?,?)", w.Key, raw); err != nil {
			return err
		}
		if err = n.files.Replace(w.Key, h.Hash, w.Data); err != nil {
			return err
		}
		actual, err := n.files.Read(w.Key)
		if err != nil {
			return err
		}
		if Hash(actual) != w.Next.Hash {
			return ErrChanged
		}
	}
	if err = n.commit(w.Key, w.Next); err != nil {
		return err
	}
	n.j.Record(journal.Event{Kind: "sync.applied"})
	return nil
}
