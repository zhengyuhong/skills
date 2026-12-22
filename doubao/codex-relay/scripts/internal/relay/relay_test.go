package relay

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"codex-relay/internal/store"
)

func TestNodeDigests(t *testing.T) {
	// Fixtures produced with JSON.stringify and node:crypto before migration.
	if digest(append(js([]*string{nil, nil, nil}), '\n')) != "6e845d8e21fa6c5cc5495bad50205a3c52f8ef63f9b54ff0da4d317b7f34e14e" {
		t.Fatal("account changed")
	}
	if digest(js("中<&>\u2028\\u2028\u2029😀")) != "0fde5769746c3d7feeaf1816ba119c18f5e4ec76dfb2b11d20a0a815240fe0ba" {
		t.Fatal("text changed")
	}
	raw := json.RawMessage(`{"id":"turn-A","status":"completed","extra":"世界<&>","items":[]}`)
	v, e := inspect(thread{Summary: store.Summary{ID: "thread-A"}, Turns: []json.RawMessage{raw}}, []string{}, store.State{})
	if e != nil || v.binding != "10f91da6eef87ee636b922d8e0cfe49797f16de122ae043ae7346e4bd2fdbff8" {
		t.Fatal("confirmation binding changed", e)
	}
}

func TestCommandValidation(t *testing.T) {
	for _, s := range []string{"thread enter --thread-id 1", "thread enter --thread-id ../x", "message send --thread-id a --thread-id b", "message ack --thread-id x", "rpc thread/read --json {}", "rpc thread/list --json null", "rpc thread/list --json {\"all\":true}", "rpc thread/queue/add", "thread create --project-id x --root 0", "decision approve --thread-id t --token? abc"} {
		if _, e := parse(strings.Fields(s), strings.NewReader("x")); e == nil {
			t.Fatal(s)
		}
	}
	args := strings.Fields("message send --thread-id test")
	for _, s := range []string{" ", string([]byte{0xff}), strings.Repeat("字", 16001), strings.Repeat("x", 65537)} {
		if _, e := parse(args, strings.NewReader(s)); e == nil {
			t.Fatal("invalid text accepted")
		}
	}
	body := strings.Repeat("😀", 16000)
	c, e := parse(args, strings.NewReader(body+"\r\n"))
	if e != nil || c.text != body {
		t.Fatal("unicode input", e)
	}
}

func TestFirstDeliveryAndHistory(t *testing.T) {
	first := json.RawMessage(`{"id":"one","status":"completed","items":[{"type":"userMessage","clientId":"cid"},{"type":"agentMessage","phase":"final_answer","text":"first"},{"type":"agentMessage","phase":"commentary","text":"wrong"}]}`)
	th := thread{Turns: []json.RawMessage{first}}
	row := store.State{Receipt: &store.Receipt{CID: "cid"}}
	if !matchesFirst(th, row.Receipt) || matchesFirst(th, nil) || matchesFirst(th, &store.Receipt{CID: "else"}) {
		t.Fatal("catalog retry matched wrong receipt")
	}
	for i := 2; i <= 7; i++ {
		th.Turns = append(th.Turns, json.RawMessage(fmt.Sprintf(`{"id":"%d","status":"failed"}`, i)))
	}
	if matchesFirst(th, row.Receipt) {
		t.Fatal("multiple turns")
	}
	v, e := inspect(th, []string{}, row)
	if e != nil || *v.delivery.Text != "first" || v.latest.Ref != "7" {
		t.Fatal(e)
	}
	cmd := command{op: "unread"}
	batch, e := query(cmd, v, &row)
	if e != nil || batch["more"] != true || len(batch["replies"].([]reply)) != 5 {
		t.Fatal(e)
	}
	if _, e = query(command{op: "ack", key: row.Played.Token}, v, &row); e != nil {
		t.Fatal(e)
	}
	batch, e = query(cmd, v, &row)
	if e != nil || batch["more"] != false || len(batch["replies"].([]reply)) != 2 {
		t.Fatal(e)
	}
	th.Turns = append(th.Turns, first)
	if _, e = inspect(th, []string{}, row); e == nil {
		t.Fatal("conflicting receipts")
	}
}

func TestDecisionBinding(t *testing.T) {
	for _, expired := range []bool{true, false} {
		row := store.State{}
		v := view{binding: "original"}
		if _, e := stage(command{op: "prepare", text: "hello"}, &row, v); e != nil {
			t.Fatal(e)
		}
		key := row.Question.Token
		if expired {
			row.Question.Expires = now() - 1
		} else {
			v.binding = "different"
		}
		checkDecision(&row, v)
		if _, e := resolve(command{op: "approve", key: key}, row.Question); e == nil || !row.ReviewRequired {
			t.Fatal("stale approval")
		}
	}
}

func TestAppendCommands(t *testing.T) {
	for _, line := range []string{
		"message steer --thread-id test",
		"message queue --thread-id test --turn-id turn",
		"message wait --thread-id test --wait-seconds 0",
		"message send --thread-id test --wait-seconds 61",
		"message status --thread-id test --message-id ../bad",
		"decision prepare --thread-id test --mode steer",
		"decision prepare --thread-id test --mode queue --turn-id turn",
		"rpc thread/queue/start",
		"rpc turn/steer",
	} {
		if _, err := parse(strings.Fields(line), strings.NewReader("补充")); err == nil {
			t.Fatal("unexpectedly allowed", line)
		}
	}
	for _, tc := range []struct {
		line, mode, turn string
		wait             int
	}{
		{"message send --thread-id test --wait-seconds 0", "send", "", 0},
		{"message send --thread-id test --wait-seconds 3", "send", "", 3},
		{"message queue --thread-id test", "queue", "", 0},
		{"message steer --thread-id test --turn-id turn", "steer", "turn", 0},
		{"decision prepare --thread-id test --mode steer --turn-id turn", "steer", "turn", 60},
	} {
		c, err := parse(strings.Fields(tc.line), strings.NewReader("补充\n"))
		if err != nil || c.mode != tc.mode || c.turn != tc.turn || c.wait != tc.wait || c.text != "补充" {
			t.Fatal("command contract", tc.line, err)
		}
	}
}

func TestProjectNumbering(t *testing.T) {
	raw := []json.RawMessage{
		json.RawMessage(`{"id":"b","createdAt":2,"extra":"preserve"}`),
		json.RawMessage(`{"id":"c","createdAt":1}`),
		json.RawMessage(`{"id":"a","createdAt":2}`),
	}
	ps, err := orderProjects(raw)
	if err != nil || len(ps) != 3 {
		t.Fatalf("invalid directory: %v", err)
	}
	for i, want := range []struct {
		id    string
		index int
	}{{"c", 1}, {"a", 2}, {"b", 0}} {
		if ps[i].ID != want.id || string(ps[i].raw) != string(raw[want.index]) {
			t.Errorf("inconsistent project number %d: %+v", i+1, ps[i])
		}
	}
}
