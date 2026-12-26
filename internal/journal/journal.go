// Package journal stores server observations separately from untrusted Pi files.
// The database must be on private, persistent local storage, never the shared home.
package journal

import (
	"database/sql"
	"errors"
	"fmt"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"git.buetow.org/assistants/internal/bots"
	_ "modernc.org/sqlite"
)

// Event deliberately has no payload, error string, path or caller-supplied ID.
type Event struct {
	Seq      int64     `json:"origin_sequence,omitempty"`
	ID       string    `json:"event_id"`
	Origin   string    `json:"origin,omitempty"`
	At       time.Time `json:"recorded_at"`
	Kind     string    `json:"kind"`
	Bot      string    `json:"bot,omitempty"`
	Chat     string    `json:"chat,omitempty"`
	Run      string    `json:"run_id,omitempty"`
	Parent   string    `json:"parent_event_id,omitempty"`
	Duration int64     `json:"duration_us,omitempty"`
}

type Journal struct {
	DB      *sql.DB
	Origin  string
	dropped atomic.Uint64
	mu      sync.RWMutex
	closed  bool
	queue   chan Event
	done    chan struct{}
}

const schema = `
CREATE TABLE IF NOT EXISTS identity(singleton INTEGER PRIMARY KEY CHECK(singleton=1), origin TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS events(
 seq INTEGER PRIMARY KEY AUTOINCREMENT, id TEXT NOT NULL UNIQUE,
 recorded TEXT NOT NULL, kind TEXT NOT NULL, bot TEXT, chat TEXT, run TEXT, parent TEXT, duration INTEGER);
CREATE TABLE IF NOT EXISTS imported(local INTEGER PRIMARY KEY,origin TEXT NOT NULL,source INTEGER NOT NULL);
CREATE TABLE IF NOT EXISTS received(origin TEXT PRIMARY KEY,last INTEGER NOT NULL);
CREATE TRIGGER IF NOT EXISTS prune_source AFTER DELETE ON events BEGIN DELETE FROM imported WHERE local=OLD.seq; END;
CREATE INDEX IF NOT EXISTS chat_seq ON events(chat,seq);
`

func Open(dir string) (*Journal, error) {
	if !filepath.IsAbs(dir) {
		return nil, errors.New("journal requires an absolute directory")
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	st, err := os.Lstat(dir)
	if err != nil || !st.IsDir() || st.Mode().Perm()&0077 != 0 {
		return nil, errors.New("journal directory must be private (0700)")
	}
	u := url.URL{Scheme: "file", Path: filepath.Join(dir, "journal.db")}
	db, err := sql.Open("sqlite", u.String()+"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=synchronous(FULL)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	j := &Journal{DB: db, queue: make(chan Event, 8192), done: make(chan struct{})}
	if err = j.init(); err != nil {
		db.Close()
		return nil, err
	}
	go j.write()
	return j, nil
}

func (j *Journal) init() error {
	if _, err := j.DB.Exec(schema); err != nil {
		return err
	}
	if _, err := j.DB.Exec("INSERT OR IGNORE INTO identity VALUES(1,?)", bots.NewID()); err != nil {
		return err
	}
	return j.DB.QueryRow("SELECT origin FROM identity WHERE singleton=1").Scan(&j.Origin)
}

// Record never waits for a disk or a provider while a chat lock is held.
func (j *Journal) Record(e Event) {
	if j == nil {
		return
	}
	if e.ID == "" {
		e.ID = bots.NewID()
	}
	if e.At.IsZero() {
		e.At = time.Now().UTC()
	}
	j.mu.RLock()
	defer j.mu.RUnlock()
	if j.closed {
		return
	}
	select {
	case j.queue <- e:
	default:
		j.lost(1)
	}
}

func (j *Journal) lost(n int) {
	if j.dropped.Add(uint64(n)) == uint64(n) {
		log.Print("journal: events dropped, check storage and queue capacity")
	}
}
func (j *Journal) Dropped() uint64 { return j.dropped.Load() }

func (j *Journal) write() {
	defer close(j.done)
	sincePrune := 0
	for first := range j.queue {
		batch := []Event{first}
		for n := min(len(j.queue), 255); n > 0; n-- {
			batch = append(batch, <-j.queue)
		}
		if err := j.append(batch); err != nil {
			j.lost(len(batch))
			continue
		}
		sincePrune += len(batch)
		if sincePrune >= 1024 {
			// The local activity feed is bounded independently of replication state.
			_, err := j.DB.Exec("DELETE FROM events WHERE seq <= (SELECT max(seq) FROM events)-100000")
			if err != nil {
				log.Print("journal: could not prune old activity")
			}
			sincePrune = 0
		}
	}
}

func (j *Journal) append(batch []Event) error {
	tx, err := j.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, e := range batch {
		_, err = tx.Exec("INSERT INTO events(id,recorded,kind,bot,chat,run,parent,duration) VALUES(?,?,?,?,?,?,?,?)",
			e.ID, e.At.UTC().Format(time.RFC3339Nano), e.Kind, e.Bot, e.Chat, e.Run, e.Parent, e.Duration)
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (j *Journal) Close() error {
	j.mu.Lock()
	if !j.closed {
		j.closed = true
		close(j.queue)
	}
	j.mu.Unlock()
	<-j.done
	return j.DB.Close()
}

func (j *Journal) Recent(chat string, before int64, limit int) ([]Event, error) {
	if limit < 1 || limit > 200 {
		return nil, fmt.Errorf("invalid history limit")
	}
	q := "SELECT seq,id,recorded,kind,bot,chat,run,parent,duration,COALESCE((SELECT origin FROM imported WHERE local=events.seq),?) FROM events WHERE 1=1"
	args := []any{j.Origin}
	if chat != "" {
		q += " AND chat=?"
		args = append(args, chat)
	}
	if before > 0 {
		q += " AND seq<?"
		args = append(args, before)
	}
	rows, err := j.DB.Query(q+" ORDER BY seq DESC LIMIT ?", append(args, limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []Event{}
	for rows.Next() {
		e := Event{Origin: j.Origin}
		var at string
		if err = rows.Scan(&e.Seq, &e.ID, &at, &e.Kind, &e.Bot, &e.Chat, &e.Run, &e.Parent, &e.Duration, &e.Origin); err != nil {
			return nil, err
		}
		if e.At, err = time.Parse(time.RFC3339Nano, at); err != nil {
			return nil, err
		}
		list = append(list, e)
	}
	return list, rows.Err()
}
