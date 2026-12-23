package relay

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"

	"codex-relay/internal/appserver"
)

// History comes from the verified thread, including turns started by other
// clients. Never marshal raw thread items or use the unread position here.
type historyEvent struct {
	Turn         string `json:"turn_id"`
	Kind         string `json:"kind"`
	Text         string `json:"text"`
	Continuation bool   `json:"continuation,omitempty"`
}

type historyItem struct {
	Type, Text, Phase, Status string
	Summary                   []string
	Content                   json.RawMessage
}

func (i historyItem) display() (string, string) {
	switch i.Type {
	case "userMessage":
		var parts []struct{ Type, Text string }
		if json.Unmarshal(i.Content, &parts) != nil {
			return "request", "[请求内容不可用]"
		}
		var body strings.Builder
		for _, p := range parts {
			switch p.Type {
			case "text":
				body.WriteString(p.Text)
			case "localImage", "image":
				body.WriteString("[图片]")
			default:
				body.WriteString("[附件或引用]")
			}
		}
		return "request", body.String()
	case "agentMessage":
		switch i.Phase {
		case "commentary":
			return "commentary", i.Text
		case "", "final_answer":
			return "reply", i.Text
		}
	case "plan":
		return "plan", i.Text
	case "reasoning":
		// Content is never a substitute for an absent public summary.
		return "reasoning", strings.Join(i.Summary, "\n")
	default:
		if action := actions[i.Type]; action != "" {
			switch i.Status {
			case "failed", "declined", "cancelled", "interrupted":
				return "action_failed", action + "未成功"
			case "inProgress", "pending":
				return "action_started", "正在" + action
			default:
				return "action_finished", action + "已结束"
			}
		}
	}
	return "", ""
}

func turnEvents(raw json.RawMessage) ([]historyEvent, string, error) {
	var x struct {
		ID, Status  string
		CompletedAt float64
		Items       []historyItem
	}
	if json.Unmarshal(raw, &x) != nil || x.ID == "" {
		return nil, "", userError("会话或历史不符")
	}
	var events []historyEvent
	for _, item := range x.Items {
		kind, text := item.display()
		if strings.TrimSpace(text) == "" {
			continue
		}
		text = strings.Map(func(r rune) rune {
			if unicode.IsControl(r) && r != '\n' && r != '\t' {
				return ' '
			}
			return r
		}, text)
		// Redact before splitting to avoid leaking credentials across pages.
		body := []rune(privateText.ReplaceAllString(text, "[已隐藏]"))
		for offset := 0; offset < len(body); offset += 2000 {
			events = append(events, historyEvent{x.ID, kind, string(body[offset:min(offset+2000, len(body))]), offset > 0})
		}
	}
	state := turn{Status: x.Status, CompletedAt: x.CompletedAt}
	if !state.final() {
		return events, "inProgress", nil
	}
	if x.Status == "failed" || x.Status == "interrupted" {
		events = append(events, historyEvent{Turn: x.ID, Kind: "status", Text: *state.reply().Text})
	}
	return events, x.Status, nil
}

// The two endpoints are independent. Scrolling backwards must not consume
// later events. Bind each position to its thread and visible content so a
// changed or rolled back turn cannot silently skip to another message.
func timeline(t thread, c command) (Object, error) {
	start := "start_" + digest([]byte(t.ID))[:20]
	cursor := func(n, pos int, e historyEvent) string {
		return fmt.Sprintf("p%d_%d_%s", n, pos, digest(js([]any{t.ID, e}))[:20])
	}
	forward := c.since != ""
	anchor := c.before
	step, n, pos := -1, len(t.Turns)-1, 0
	if forward {
		step, n, anchor = 1, 0, c.since
		if anchor == start {
			anchor = ""
		}
	}
	const stale = userError("会话游标已失效，请重新查看近期记录")
	if anchor != "" {
		if _, err := fmt.Sscanf(anchor, "p%d_%d_", &n, &pos); err != nil || n < 0 || n >= len(t.Turns) || pos < 0 {
			return nil, stale
		}
	}
	events := []historyEvent{}
	first, last := "", c.since
	status := "empty"
	more := false
	length, turns := 0, 0
	for ; n >= 0 && n < len(t.Turns); n += step {
		batch, state, err := turnEvents(t.Turns[n])
		if err != nil {
			return nil, err
		}
		if n == len(t.Turns)-1 {
			status = state
		}
		if anchor != "" {
			if pos >= len(batch) || cursor(n, pos, batch[pos]) != anchor {
				return nil, stale
			}
			pos += step
			anchor = ""
		} else if forward {
			pos = 0
		} else {
			pos = len(batch) - 1
		}
		if pos < 0 || pos >= len(batch) {
			continue
		}
		turns++
		for ; pos >= 0 && pos < len(batch); pos += step {
			e := batch[pos]
			length += len([]rune(e.Text))
			if turns > 3 || len(events) >= 16 || length > 8000 {
				more = true
				break
			}
			if len(events) == 0 {
				first = cursor(n, pos, e)
			}
			last = cursor(n, pos, e)
			events = append(events, e)
		}
		if more {
			break
		}
	}
	if !forward {
		slices.Reverse(events)
		first, last = last, first
	}
	if last == "" {
		last = start
	}
	out := Object{"events": events, "cursor": last, "more": more}
	if first != "" {
		out["first"] = first
	}
	if forward {
		out["direction"] = "newer"
	} else {
		out["direction"] = "older"
	}
	if c.before == "" && !(forward && more) {
		out["status"] = status
	}
	return out, nil
}

// Wait only while a turn is running. A separate read-only connection can
// observe external writers without occupying their socket or resuming a queue.
func (s *session) readTimeline(t thread, c command) (Object, error) {
	deadline := time.Now().Add(time.Duration(c.wait) * time.Second)
	for {
		out, err := timeline(t, c)
		if err != nil || c.wait == 0 || len(out["events"].([]historyEvent)) > 0 || out["status"] != "inProgress" {
			return out, err
		}
		left := time.Until(deadline)
		if left <= 100*time.Millisecond {
			out["timeout"] = true
			return out, nil
		}
		time.Sleep(min(1500*time.Millisecond, left-80*time.Millisecond))
		s.client.Deadline = deadline
		t, _, err = s.target(c.id)
		if errors.Is(err, appserver.ErrTimeout) {
			out["timeout"] = true
			return out, nil
		}
		if err != nil {
			return nil, err
		}
	}
}
