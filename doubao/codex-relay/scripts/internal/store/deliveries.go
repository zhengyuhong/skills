package store

import (
	"database/sql"
	"errors"
)

// A steer has its own CID, but shares the parent's turn. Queue positions are
// never cached: Codex can reorder or consume submissions between calls.
const deliverySchema = `
CREATE TABLE IF NOT EXISTS deliveries (
 thread_id TEXT NOT NULL, message_id TEXT NOT NULL,
 mode TEXT NOT NULL, parent_message_id TEXT NOT NULL DEFAULT '',
 target_turn TEXT NOT NULL DEFAULT '', turn_id TEXT NOT NULL DEFAULT '',
 queue_id TEXT NOT NULL DEFAULT '', status TEXT NOT NULL,
 content_hash TEXT NOT NULL, created_at REAL NOT NULL, completed_at REAL,
 PRIMARY KEY(thread_id,message_id)
);
CREATE INDEX IF NOT EXISTS delivery_dedup ON deliveries(thread_id,mode,content_hash,created_at);
`

type Delivery struct {
	Receipt
	Mode, Parent, Target, Turn, Queue, Status string
}

func insertDelivery(tx *sql.Tx, id string, d Delivery) error {
	_, err := tx.Exec(`INSERT INTO deliveries(thread_id,message_id,mode,parent_message_id,target_turn,turn_id,status,content_hash,created_at)
 VALUES(?,?,?,?,?,?,'unconfirmed',?,?)`, id, d.CID, d.Mode, d.Parent, d.Target, d.Turn, d.Hash, d.At)
	return err
}

func (s *Store) importReceipt(id string, r *Receipt) error {
	var exists bool
	if err := s.db.QueryRow("SELECT EXISTS(SELECT 1 FROM deliveries WHERE thread_id=? AND message_id=?)", id, r.CID).Scan(&exists); err != nil || exists {
		return err
	}
	_, err := s.db.Exec("INSERT OR IGNORE INTO deliveries(thread_id,message_id,mode,status,content_hash,created_at) VALUES(?,?,'send','unconfirmed',?,?)", id, r.CID, r.Hash, r.At)
	return err
}

const selectDelivery = `SELECT message_id,content_hash,created_at,mode,parent_message_id,target_turn,turn_id,queue_id,status FROM deliveries WHERE thread_id=? `

func scanDelivery(r interface{ Scan(...any) error }) (Delivery, error) {
	var d Delivery
	err := r.Scan(&d.CID, &d.Hash, &d.At, &d.Mode, &d.Parent, &d.Target, &d.Turn, &d.Queue, &d.Status)
	return d, err
}

func (s *Store) Delivery(id, cid string) (Delivery, error) {
	return scanDelivery(s.db.QueryRow(selectDelivery+"AND message_id=?", id, cid))
}

func (s *Store) Duplicate(id string, d Delivery) (Delivery, error) {
	// Send/queue are both independent tasks. A retry after completion must not
	// accidentally become a new task simply because the queue has drained.
	q := selectDelivery + `AND mode=? AND content_hash=? AND created_at>? AND status!='rejected'
 AND (target_turn=? OR (mode!='steer' AND (turn_id=? OR ?=''))) ORDER BY created_at DESC LIMIT 1`
	prev, err := scanDelivery(s.db.QueryRow(q, id, d.Mode, d.Hash, d.At-120, d.Target, d.Target, d.Target))
	if errors.Is(err, sql.ErrNoRows) {
		return Delivery{}, nil
	}
	return prev, err
}

func (s *Store) Mark(id, cid, status, queue string) error {
	_, err := s.db.Exec("UPDATE deliveries SET status=?,queue_id=? WHERE thread_id=? AND message_id=? AND status='unconfirmed'", status, queue, id, cid)
	return err
}

type Observation struct {
	Turn, Status, Queue string
	CompletedAt         float64
}

// Only advance from evidence in the native queue or turn history. In
// particular a missing CID is not proof that a request should be resent.
func (s *Store) Reconcile(id string, seen map[string]Observation) error {
	rows, err := s.db.Query(selectDelivery+"AND completed_at IS NULL AND status!='rejected'", id)
	if err != nil {
		return err
	}
	defer rows.Close()
	var changed []Delivery
	for rows.Next() {
		d, err := scanDelivery(rows)
		if err != nil {
			return err
		}
		o, ok := seen[d.CID]
		if !ok {
			continue
		}
		if d.Turn != "" && o.Turn != "" && d.Turn != o.Turn {
			return ErrConflict
		}
		if o.Status == "queued" && d.Turn != "" || o.Status == "consumed" && d.Status == "processing" {
			continue
		}
		if o.Status != d.Status || o.Turn != d.Turn || o.Queue != "" && o.Queue != d.Queue {
			changed = append(changed, d)
		}
	}
	if err = rows.Err(); err != nil || len(changed) == 0 {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, d := range changed {
		o := seen[d.CID]
		_, err = tx.Exec(`UPDATE deliveries SET status=?,turn_id=?,queue_id=coalesce(nullif(?,''),queue_id),completed_at=nullif(?,0)
 WHERE thread_id=? AND message_id=? AND completed_at IS NULL AND status=?`, o.Status, o.Turn, o.Queue, o.CompletedAt, id, d.CID, d.Status)
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}
