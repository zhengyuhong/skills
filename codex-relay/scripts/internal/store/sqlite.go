// Package store keeps the existing Node relay database and revision contract.
package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	_ "modernc.org/sqlite"
)

type Summary struct {
	ID        string  `json:"id"`
	Name      *string `json:"name"`
	ProjectID *string `json:"projectId"`
	Cwd       string  `json:"cwd"`
	CreatedAt int64   `json:"createdAt"`
}

type Played struct {
	Base  *string `json:"base"`
	End   string  `json:"end"`
	Token string  `json:"token"`
}

type Receipt struct {
	CID  string  `json:"cid"`
	Hash string  `json:"hash"`
	At   float64 `json:"at"`
}

type Question struct {
	Mode    string  `json:"mode,omitempty"`
	TurnID  string  `json:"turn_id,omitempty"`
	Kind    string  `json:"kind"`
	Token   string  `json:"token"`
	Binding string  `json:"binding"`
	Expires float64 `json:"expires"`
	Text    string  `json:"text"`
	Ref     string  `json:"ref,omitempty"`
}

type State struct {
	Rev            int64     `json:"-"`
	Ack            *string   `json:"ack"`
	Answered       string    `json:"answered,omitempty"`
	Played         *Played   `json:"played,omitempty"`
	Receipt        *Receipt  `json:"receipt,omitempty"`
	Question       *Question `json:"question,omitempty"`
	Empty          *Summary  `json:"empty,omitempty"`
	ReviewRequired bool      `json:"reviewRequired,omitempty"`
}

var identifier = regexp.MustCompile("^[A-Za-z0-9_][A-Za-z0-9_-]{0,199}$")

func Valid(id string) bool { return identifier.MatchString(id) && strings.Trim(id, "0123456789") != "" }

type Store struct {
	db  *sql.DB
	dir string
}

func Open(account string) (*Store, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	base := filepath.Join(home, ".local", "share")
	dir, file := filepath.Join(base, "codex-remote", account), "remote.sqlite"
	if _, err = os.Stat(dir); errors.Is(err, os.ErrNotExist) {
		dir, file = filepath.Join(base, "codex-relay", account), "relay.sqlite"
	} else if err != nil {
		return nil, err
	}
	if err = os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", filepath.Join(dir, file)+"?_pragma=busy_timeout(1000)&_txlock=immediate")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err = db.Exec("CREATE TABLE IF NOT EXISTS records (id TEXT PRIMARY KEY, data TEXT NOT NULL, rev INTEGER NOT NULL)"); err != nil {
		db.Close()
		return nil, err
	}
	if _, err = db.Exec(deliverySchema + eventSchema); err != nil {
		db.Close()
		return nil, err
	}
	return &Store{db, dir}, nil
}

func (s *Store) Close() { s.db.Close() }

var ErrConflict = errors.New("会话状态已变化，请重新核实")
var ErrInvalid = errors.New("旧状态损坏，停止操作")

func parse(data []byte) (State, error) {
	var row State
	var fields map[string]json.RawMessage
	if json.Unmarshal(data, &row) != nil || json.Unmarshal(data, &fields) != nil || fields["ack"] == nil {
		return State{}, ErrInvalid
	}
	if r := row.Receipt; r != nil {
		var raw struct {
			At   *float64
			Hash *string
		}
		if json.Unmarshal(fields["receipt"], &raw) != nil || r.CID == "" || raw.At == nil || raw.Hash == nil {
			return State{}, ErrInvalid
		}
	}
	return row, nil
}

func (s *Store) Load(id string, baseline *string) (State, error) {
	if !Valid(id) {
		return State{}, ErrInvalid
	}
	var data []byte
	var rev int64
	err := s.db.QueryRow("SELECT data,rev FROM records WHERE id=?", id).Scan(&data, &rev)
	var row State
	if errors.Is(err, sql.ErrNoRows) {
		row, err = s.legacy(id, baseline)
	} else if err == nil {
		row, err = parse(data)
	}
	if err == nil && row.Receipt != nil {
		err = s.importReceipt(id, row.Receipt)
	}
	row.Rev = rev
	return row, err
}

type executor interface {
	Exec(string, ...any) (sql.Result, error)
}

func save(db executor, id string, row State) error {
	data, err := json.Marshal(row)
	if err != nil {
		return err
	}
	var result sql.Result
	if row.Rev == 0 {
		result, err = db.Exec("INSERT OR IGNORE INTO records(id,data,rev) VALUES(?,?,1)", id, string(data))
	} else {
		result, err = db.Exec("UPDATE records SET data=?,rev=rev+1 WHERE id=? AND rev=?", string(data), id, row.Rev)
	}
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrConflict
	}
	return nil
}

func (s *Store) Save(id string, row State) error { return save(s.db, id, row) }

// Reserve obtains BEGIN IMMEDIATE before checking the writer and commits
// the receipt before queue/add. A lost RPC response must never trigger a retry.
func (s *Store) Reserve(id string, row *State, check func() error, delivery *Delivery) error {
	tx, err := s.db.BeginTx(context.Background(), nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var rev int64
	if err = tx.QueryRow("SELECT rev FROM records WHERE id=?", id).Scan(&rev); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if row.Rev != rev {
		return ErrConflict
	}
	if err = check(); err != nil {
		return err
	}
	if delivery != nil {
		if err = insertDelivery(tx, id, *delivery); err != nil {
			return err
		}
	}
	if err = save(tx, id, *row); err != nil {
		return err
	}
	return tx.Commit()
}
