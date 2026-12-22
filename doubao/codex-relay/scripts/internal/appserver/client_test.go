package appserver

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

type sink struct{ bytes.Buffer }

func (*sink) Close() error { return nil }

func TestEarlyNotificationAndApproval(t *testing.T) {
	ch := make(chan frame, 3)
	ch <- frame{Method: "turn/completed"}
	ch <- frame{Method: "item/commandExecution/requestApproval", ID: json.RawMessage("5")}
	ch <- frame{ID: json.RawMessage("1"), Result: json.RawMessage("{}")}
	close(ch)
	buf := &sink{}
	c := Client{input: buf, output: ch}
	if err := c.Call("thread/queue/add", nil, nil); err != nil {
		t.Fatal(err)
	}
	if e, err := c.Next(nil); err != nil || e.Method != "turn/completed" {
		t.Fatal(e, err)
	}
	if !strings.Contains(buf.String(), "-32601") {
		t.Fatal("unexpected approval")
	}
}

func TestProgressNotifications(t *testing.T) {
	for _, method := range []string{"item/reasoning/textDelta", "item/commandExecution/outputDelta", "item/agentMessage/delta", "rawResponseItem/completed"} {
		if observe(method) {
			t.Fatal("unexpected event", method)
		}
	}
	ch := make(chan frame, 2)
	var m frame
	if err := json.Unmarshal([]byte(`{"method":"item/reasoning/summaryTextDelta","params":{"threadId":"thread","turnId":"turn","itemId":"item","summaryIndex":1,"delta":"summary"}}`), &m); err != nil {
		t.Fatal(err)
	}
	if !observe(m.Method) {
		t.Fatal("missing summary")
	}
	ch <- m
	ch <- frame{ID: json.RawMessage("1"), Result: json.RawMessage("{}")}
	close(ch)
	c := Client{input: &sink{}, output: ch}
	if err := c.Call("thread/read", nil, nil); err != nil {
		t.Fatal(err)
	}
	e, err := c.Next(nil)
	if err != nil || e.ThreadID != "thread" || e.TurnID != "turn" || e.ItemID != "item" || e.SummaryIndex != 1 || e.Delta != "summary" {
		t.Fatal(e, err)
	}
}
