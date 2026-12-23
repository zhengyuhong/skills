package store

import "slices"

// Progress is a bounded, independent log. Its sequence never doubles as an
// unread marker, a delivery receipt or permission to execute anything.
const eventSchema = `
CREATE TABLE IF NOT EXISTS progress_events (
 seq INTEGER PRIMARY KEY AUTOINCREMENT,
 thread_id TEXT NOT NULL, turn_id TEXT NOT NULL,
 kind TEXT NOT NULL, text TEXT NOT NULL, at_ms INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS progress_turn ON progress_events(thread_id,turn_id,seq);
CREATE INDEX IF NOT EXISTS progress_thread ON progress_events(thread_id,seq);
`

type ProgressEvent struct {
	Seq  int64  `json:"seq"`
	Kind string `json:"kind"`
	Text string `json:"text"`
	At   int64  `json:"at_ms"`
}

func (s *Store) RecordEvent(id, turn string, event ProgressEvent) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.Exec(`INSERT INTO progress_events(thread_id,turn_id,kind,text,at_ms) VALUES(?,?,?,?,?)`, id, turn, event.Kind, event.Text, event.At); err != nil {
		return err
	}
	if _, err = tx.Exec(`DELETE FROM progress_events WHERE thread_id=? AND seq <=
 (SELECT seq FROM progress_events WHERE thread_id=? ORDER BY seq DESC LIMIT 1 OFFSET 200)`, id, id); err != nil {
		return err
	}
	return tx.Commit()
}

// Without a cursor, start with the newest page in chronological order.
// With a cursor, never skip an unread page when more than ten events arrive.
func (s *Store) Events(id, turn string, after int64, op string) ([]ProgressEvent, bool, error) {
	q := "SELECT seq, kind, text, at_ms FROM progress_events WHERE thread_id=? AND turn_id=? AND seq>?"
	if op == "reasoning" {
		q += " AND kind='reasoning'"
	}
	switch {
	case op != "events":
		q += " ORDER BY seq DESC LIMIT 1"
	case after < 0:
		q += " ORDER BY seq DESC LIMIT 10"
	default:
		q += " ORDER BY seq ASC LIMIT 11"
	}
	rows, err := s.db.Query(q, id, turn, after)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	list := []ProgressEvent{}
	for rows.Next() {
		var e ProgressEvent
		if err = rows.Scan(&e.Seq, &e.Kind, &e.Text, &e.At); err != nil {
			return nil, false, err
		}
		list = append(list, e)
	}
	if err = rows.Err(); err != nil {
		return nil, false, err
	}
	if after < 0 {
		slices.Reverse(list)
	}
	return list[:min(10, len(list))], len(list) > 10, nil
}
