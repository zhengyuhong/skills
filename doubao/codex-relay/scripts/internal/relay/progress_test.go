package relay

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"codex-relay/internal/appserver"
	"codex-relay/internal/store"
)

func TestProgressProjection(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	db, err := store.Open("one")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var stream progressStream
	feed := func(method, params string) {
		t.Helper()
		var e appserver.Event
		if err := json.Unmarshal([]byte(params), &e); err != nil {
			t.Fatal(err)
		}
		e.ThreadID, e.TurnID, e.Method = "thread", "turn", method
		stream.observe(db, e)
	}
	feed("item/reasoning/summaryTextDelta", `{"itemId":"r","delta":"公开"}`)
	feed("item/reasoning/summaryTextDelta", `{"itemId":"r","delta":"摘要"}`)
	feed("item/reasoning/summaryTextDelta", `{"itemId":"r","summaryIndex":1,"delta":"第二段"}`)
	stream.changed = time.Now().Add(-time.Second)
	stream.flushQuiet(db)
	feed("item/completed", `{"item":{"id":"r","type":"reasoning","summary":["公开摘要","第二段"],"content":["HIDDEN"]}}`)
	feed("item/completed", `{"item":{"type":"reasoning","content":["HIDDEN"]}}`)
	feed("item/completed", `{"item":{"type":"agentMessage","phase":"final_answer","text":"HIDDEN"}}`)
	feed("item/started", `{"item":{"type":"commandExecution","command":"HIDDEN"}}`)
	feed("item/completed", `{"item":{"type":"commandExecution","aggregatedOutput":"HIDDEN","status":"failed"}}`)
	feed("turn/plan/updated", `{"plan":[{"step":"完成","status":"completed"},{"step":"运行测试","status":"inProgress"}]}`)
	feed("item/completed", `{"item":{"type":"agentMessage","phase":"commentary","text":"正在检查 /Users/HIDDEN/test token=HIDDEN https://example.invalid/HIDDEN"}}`)
	events, more, err := db.Events("thread", "turn", 0, "events")
	if err != nil || more || len(events) != 5 {
		t.Fatalf("events=%v err=%v", events, err)
	}
	if events[0].Text != "公开摘要 第二段" || events[2].Kind != "action_failed" || !strings.Contains(events[3].Text, "1/2") || !strings.Contains(events[3].Text, "运行测试") {
		t.Fatal(events)
	}
	for _, e := range events {
		if strings.Contains(e.Text, "HIDDEN") {
			t.Fatal("private data in log")
		}
	}
	if len([]rune(excerpt(strings.Repeat("甲", 801)))) != 800 {
		t.Fatal("unicode limit")
	}
}

func TestProgressOptions(t *testing.T) {
	for _, op := range []string{"progress", "events", "reasoning"} {
		base := "message " + op + " --thread-id test"
		c, err := parse(strings.Fields(base), nil)
		if err != nil || c.wait != 0 || c.after != -1 {
			t.Fatal(op, err)
		}
		c, err = parse(strings.Fields(base+" --message-id example --wait-seconds 60 --after 0"), nil)
		if err != nil || c.wait != 60 || c.after != 0 || c.mid != "example" {
			t.Fatal(op, err)
		}
		for _, invalid := range []string{" --after -1", " --after 2.0", " --after 1 --after 2", " --wait-seconds 61", " --after 9223372036854775808"} {
			if _, err := parse(strings.Fields(base+invalid), nil); err == nil {
				t.Fatal(invalid)
			}
		}
	}
}
