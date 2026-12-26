package journal

import (
	"errors"
	"time"
)

// Cursor survives pruning. It only advances in the transaction that
// adds the events, so an interrupted exchange can be repeated.
func (j *Journal) Cursor(origin string) (int64, error) {
	var seq int64
	err := j.DB.QueryRow("SELECT COALESCE(max(last),0) FROM received WHERE origin=?", origin).Scan(&seq)
	return seq, err
}

const Page = 512

func (j *Journal) Outgoing(after int64) ([]Event, error) {
	rows, err := j.DB.Query(`SELECT seq,id,recorded,kind,bot,chat,run,parent,duration FROM events
 WHERE seq>? AND NOT EXISTS(SELECT 1 FROM imported WHERE imported.local=events.seq)
 ORDER BY seq LIMIT ?`, after, Page)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var batch []Event
	for rows.Next() {
		e := Event{Origin: j.Origin}
		var at string
		if err = rows.Scan(&e.Seq, &e.ID, &at, &e.Kind, &e.Bot, &e.Chat, &e.Run, &e.Parent, &e.Duration); err != nil {
			return nil, err
		}
		if e.At, err = time.Parse(time.RFC3339Nano, at); err != nil {
			return nil, err
		}
		batch = append(batch, e)
	}
	return batch, rows.Err()
}

func (j *Journal) Receive(origin string, batch []Event) error {
	if len(batch) == 0 {
		return nil
	}
	if len(batch) > Page || origin == j.Origin || origin == "" {
		return errors.New("invalid event source")
	}
	tx, err := j.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var last int64
	if err = tx.QueryRow("SELECT COALESCE(max(last),0) FROM received WHERE origin=?", origin).Scan(&last); err != nil {
		return err
	}
	for i, e := range batch {
		if e.Seq <= 0 || i > 0 && e.Seq <= batch[i-1].Seq || e.Origin != origin || e.ID == "" || e.At.IsZero() || len(e.Kind) > 128 {
			return errors.New("invalid event")
		}
		if e.Seq <= last {
			continue
		}
		res, err := tx.Exec("INSERT INTO events(id,recorded,kind,bot,chat,run,parent,duration) VALUES(?,?,?,?,?,?,?,?)", e.ID, e.At.UTC().Format(time.RFC3339Nano), e.Kind, e.Bot, e.Chat, e.Run, e.Parent, e.Duration)
		if err != nil {
			return err
		}
		seq, err := res.LastInsertId()
		if err != nil {
			return err
		}
		if _, err = tx.Exec("INSERT INTO imported VALUES(?,?,?)", seq, origin, e.Seq); err != nil {
			return err
		}
		last = e.Seq
	}
	if _, err = tx.Exec("INSERT OR REPLACE INTO received VALUES(?,?)", origin, last); err != nil {
		return err
	}
	return tx.Commit()
}
