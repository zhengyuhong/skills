package relay

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"codex-relay/internal/store"
)

func TestTimelineProjection(t *testing.T) {
	raw := json.RawMessage(`{"id":"other-client","status":"completed","items":[
      {"type":"userMessage","content":[{"type":"text","text":"第一行\n第二行"},{"type":"image","url":"HIDDEN"}]},
      {"type":"reasoning","content":["HIDDEN"]},
      {"type":"reasoning","summary":["公开","摘要"],"content":["HIDDEN"]},
      {"type":"agentMessage","phase":"commentary","text":"核对 token=HIDDEN"},
      {"type":"plan","text":"计划"},
      {"type":"commandExecution","status":"failed","command":"HIDDEN","aggregatedOutput":"HIDDEN"},
      {"type":"functionCallOutput","output":"HIDDEN"},
      {"type":"agentMessage","phase":"final_answer","text":"多行\n回复"}
    ]}`)
	ev, status, err := turnEvents(raw)
	if err != nil || status != "completed" || len(ev) != 6 || strings.Contains(string(js(ev)), "HIDDEN") {
		t.Fatal(ev, status, err)
	}
	for n, k := range []string{"request", "reasoning", "commentary", "plan", "action_failed", "reply"} {
		if ev[n].Kind != k || ev[n].Turn != "other-client" {
			t.Fatal(ev)
		}
	}
	if ev[0].Text != "第一行\n第二行[图片]" || ev[1].Text != "公开\n摘要" || ev[5].Text != "多行\n回复" {
		t.Fatal(ev)
	}
	for _, x := range []struct {
		state string
		at    int
		want  string
		count int
	}{{"failed", 0, "failed", 1}, {"interrupted", 1, "interrupted", 1}, {"interrupted", 0, "inProgress", 0}} {
		ev, status, err := turnEvents(json.RawMessage(fmt.Sprintf(`{"id":"turn","status":"%s","completedAt":%d}`, x.state, x.at)))
		if err != nil || status != x.want || len(ev) != x.count {
			t.Fatal(ev, status, err)
		}
	}
}

func TestTimelinePaging(t *testing.T) {
	th := thread{Summary: store.Summary{ID: "thread"}}
	read := func(c command) Object {
		t.Helper()
		p, e := timeline(th, c)
		if e != nil {
			t.Fatal(e)
		}
		return p
	}
	start := read(command{})["cursor"].(string)
	for i := 0; i < 7; i++ {
		th.Turns = append(th.Turns, json.RawMessage(fmt.Sprintf(`{"id":"t%d","status":"completed","items":[{"type":"agentMessage","text":"%d"}]}`, i, i)))
	}
	latest := read(command{})
	if latest["more"] != true || latest["events"].([]historyEvent)[0].Text != "4" {
		t.Fatal(latest)
	}
	older := read(command{before: latest["first"].(string)})
	if older["more"] != true || older["events"].([]historyEvent)[0].Text != "1" {
		t.Fatal(older)
	}
	step := read(command{since: start})
	var seen string
	for {
		for _, e := range step["events"].([]historyEvent) {
			seen += e.Text
		}
		if step["more"] != true {
			break
		}
		step = read(command{since: step["cursor"].(string)})
	}
	if seen != "0123456" || step["cursor"] != latest["cursor"] {
		t.Fatal(seen, step)
	}
	c := command{since: step["cursor"].(string)}
	if p := read(c); p["cursor"] != c.since || len(p["events"].([]historyEvent)) > 0 {
		t.Fatal(p)
	}
	th.ID = "different"
	if _, err := timeline(th, c); err == nil {
		t.Fatal("cross-thread cursor")
	}
	th.ID = "thread"
	th.Turns = th.Turns[:6]
	if _, err := timeline(th, c); err == nil {
		t.Fatal("rolled back cursor")
	}
}

func TestTimelineLongMessage(t *testing.T) {
	body := strings.Repeat("长", 10123)
	th := thread{Summary: store.Summary{ID: "thread"}, Turns: []json.RawMessage{js(Object{"id": "t", "status": "completed", "items": []Object{{"type": "agentMessage", "text": body}}})}}
	p, err := timeline(th, command{})
	if err != nil || p["more"] != true || !p["events"].([]historyEvent)[0].Continuation {
		t.Fatal(err)
	}
	prev, err := timeline(th, command{before: p["first"].(string)})
	if err != nil || prev["more"] != false {
		t.Fatal(err)
	}
	got := ""
	for _, page := range []Object{prev, p} {
		for _, item := range page["events"].([]historyEvent) {
			got += item.Text
		}
	}
	if got != body {
		t.Fatal("lost text")
	}
}

func TestTimelineOptions(t *testing.T) {
	base := "thread timeline --thread-id tid"
	for _, bad := range []string{" --since here --before there", " --after 0", " --wait-seconds 1", " --since a --wait-seconds 61"} {
		if _, err := parse(strings.Fields(base+bad), nil); err == nil {
			t.Fatal(bad)
		}
	}
	c, err := parse(strings.Fields(base+" --since anchor --wait-seconds 5"), nil)
	if err != nil || c.since != "anchor" || c.wait != 5 || routed(c.op) {
		t.Fatal(c, err)
	}
}
