package store

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// Import only on first use. Old file-based approvals and playback tokens
// cannot authorize anything after migration. Never rewrite the source files.
func (s *Store) legacy(id string, baseline *string) (State, error) {
	row := State{Ack: baseline}
	path := filepath.Join(s.dir, id)
	if data, err := os.ReadFile(path + ".json"); err == nil {
		old, err := parse(data)
		if err != nil {
			return State{}, err
		}
		row = State{Ack: old.Ack, Answered: old.Answered, Receipt: old.Receipt, ReviewRequired: old.Question != nil}
	} else if !errors.Is(err, os.ErrNotExist) {
		return State{}, err
	}
	if data, err := os.ReadFile(path + ".empty"); err == nil {
		var e Summary
		if json.Unmarshal(data, &e) != nil || e.ID != id || e.ProjectID == nil || *e.ProjectID == "" || e.Name == nil || *e.Name == "" || e.Cwd == "" {
			return State{}, ErrInvalid
		}
		row.Empty = &e
	} else if !errors.Is(err, os.ErrNotExist) {
		return State{}, err
	}
	return row, nil
}

func (s *Store) Candidates() ([]Summary, error) {
	ids := map[string]bool{}
	rows, err := s.db.Query("SELECT id FROM records WHERE json_type(data,'$.empty')='object'")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			return nil, err
		}
		ids[id] = true
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	files, err := os.ReadDir(s.dir)
	if err != nil {
		return nil, err
	}
	for _, file := range files {
		if id, ok := strings.CutSuffix(file.Name(), ".empty"); ok {
			ids[id] = true
		}
	}
	var out []Summary
	for id := range ids {
		row, err := s.Load(id, nil)
		if err != nil {
			return nil, err
		}
		if row.Empty != nil {
			out = append(out, *row.Empty)
		}
	}
	return out, nil
}
