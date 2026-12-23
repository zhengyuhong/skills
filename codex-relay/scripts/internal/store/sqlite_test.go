package store

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func testStore(t *testing.T) *Store {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	s, e := Open("account")
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(s.Close)
	return s
}

func TestRevisionAndRollback(t *testing.T) {
	s := testStore(t)
	const id = "thread"
	if e := s.Save(id, State{}); e != nil {
		t.Fatal(e)
	}
	row, e := s.Load(id, nil)
	if e != nil {
		t.Fatal(e)
	}
	if e = s.Reserve(id, &row, func() error { return errors.New("abort") }, nil); e == nil {
		t.Fatal("rollback missed")
	}
	if e = s.Reserve(id, &row, func() error { row.Receipt = &Receipt{CID: "cid", At: 100, Hash: "hash"}; return nil }, nil); e != nil {
		t.Fatal(e)
	}
	if e = s.Save(id, row); !errors.Is(e, ErrConflict) {
		t.Fatal("stale save", e)
	}
	if e = s.Reserve(id, &row, func() error { t.Fatal("stale reservation ran"); return nil }, nil); !errors.Is(e, ErrConflict) {
		t.Fatal(e)
	}
	r, e := s.Load(id, nil)
	if e != nil || r.Rev != 2 || r.Receipt.CID != "cid" {
		t.Fatal(e)
	}
}

func TestLegacyFiles(t *testing.T) {
	s := testStore(t)
	path := filepath.Join(s.dir, "test")
	data := `{"ack":"old","answered":"past","receipt":{"cid":"cid","hash":"prev","at":123.5},"question":{"token":"expired"},"played":{"token":"expired"}}`
	for suffix, value := range map[string]string{".json": data, ".empty": `{"id":"test","name":"标题","cwd":"/work","projectId":"project","createdAt":42}`} {
		if e := os.WriteFile(path+suffix, []byte(value), 0600); e != nil {
			t.Fatal(e)
		}
	}
	candidates, e := s.Candidates()
	if e != nil || len(candidates) != 1 {
		t.Fatal(e)
	}
	row, e := s.Load("test", nil)
	if e != nil || row.Question != nil || row.Played != nil || !row.ReviewRequired || *row.Ack != "old" || row.Answered != "past" || row.Receipt.At != 123.5 || *row.Empty.Name != "标题" {
		t.Fatal("legacy import", e)
	}
	row.Empty = nil
	if e = s.Save("test", row); e != nil {
		t.Fatal(e)
	}
	if list, e := s.Candidates(); e != nil || len(list) != 0 {
		t.Fatal("reimported old file")
	}
	if text, e := os.ReadFile(path + ".json"); e != nil || string(text) != data {
		t.Fatal("legacy file modified")
	}
	for _, input := range []string{`{}`, `{"ack":1}`, `{"ack":null,"receipt":{"cid":"x"}}`} {
		if _, e := parse([]byte(input)); !errors.Is(e, ErrInvalid) {
			t.Fatal("invalid row accepted")
		}
	}
}

func TestHistoricalReceiptAndScopedDelivery(t *testing.T) {
	s := testStore(t)
	d := Delivery{Receipt: Receipt{CID: "new", Hash: "text", At: 150}, Mode: "steer", Parent: "old", Target: "A", Turn: "A"}
	if e := s.Save("thread", State{Receipt: &Receipt{CID: "old", Hash: "legacy", At: 100}}); e != nil {
		t.Fatal(e)
	}
	row, e := s.Load("thread", nil)
	if e != nil {
		t.Fatal(e)
	}
	if r, e := s.Delivery("thread", "old"); e != nil || r.Hash != "legacy" {
		t.Fatal("migration", e)
	}
	if e = s.Reserve("thread", &row, func() error { return nil }, &d); e != nil {
		t.Fatal(e)
	}
	if e = s.Mark("thread", "new", "accepted", ""); e != nil {
		t.Fatal(e)
	}
	if _, e = s.Delivery("other", "new"); e == nil {
		t.Fatal("cross-thread receipt")
	}
	other := d
	other.Target = "B"
	if r, e := s.Duplicate("thread", other); e != nil || r.CID != "" {
		t.Fatal("different turn was deduplicated")
	}
	if e = s.Reconcile("thread", map[string]Observation{"new": {Turn: "B", Status: "completed", CompletedAt: 250}}); !errors.Is(e, ErrConflict) {
		t.Fatal("steer escaped original turn")
	}
	if e = s.Reconcile("thread", map[string]Observation{"new": {Turn: "A", Status: "completed", CompletedAt: 250}}); e != nil {
		t.Fatal(e)
	}
	if got, e := s.Delivery("thread", "new"); e != nil || got.Status != "completed" || got.Parent != "old" {
		t.Fatal(e)
	}
}

func TestProgressPages(t *testing.T) {
	s := testStore(t)
	write := func(thread, turn, kind string) {
		t.Helper()
		if err := s.RecordEvent(thread, turn, ProgressEvent{Kind: kind, Text: "event"}); err != nil {
			t.Fatal(err)
		}
	}
	write("other", "A", "reasoning")
	for range 201 {
		write("one", "A", "plan")
	}
	read := func(thread, turn, op string, after int64, want int, more bool) []ProgressEvent {
		t.Helper()
		events, hasMore, err := s.Events(thread, turn, after, op)
		if err != nil || len(events) != want || hasMore != more {
			t.Fatalf("%v %v %v", events, hasMore, err)
		}
		return events
	}
	if got := read("one", "A", "events", 0, 10, true); got[0].Seq != 3 || got[9].Seq != 12 {
		t.Fatal("retention", got)
	}
	if got := read("one", "A", "events", 12, 10, true); got[0].Seq != 13 {
		t.Fatal("cursor skipped", got)
	}
	if got := read("one", "A", "events", -1, 10, false); got[0].Seq != 193 || got[9].Seq != 202 {
		t.Fatal("recent page", got)
	}
	read("other", "A", "reasoning", 0, 1, false)
	read("one", "A", "reasoning", 0, 0, false)
	write("one", "B", "reasoning")
	read("one", "A", "events", 202, 0, false)
	read("one", "B", "reasoning", 0, 1, false)
	write("one", "B", "action_started")
	if got := read("one", "B", "progress", 0, 1, false); got[0].Kind != "action_started" {
		t.Fatal("wrong latest", got)
	}
	read("one", "B", "reasoning", 203, 0, false)
}
