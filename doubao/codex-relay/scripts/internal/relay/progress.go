package relay

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode"

	"codex-relay/internal/appserver"
	"codex-relay/internal/store"
)

// Coalesce the public summary stream by item and section. The authoritative
// completed item can contain the same text again, or arrive without deltas.
type progressStream struct {
	thread, turn, item string
	parts              []string
	last               string
	changed            time.Time
}

var privateText = regexp.MustCompile(`(?i)(https?://[^\s]+|(?:/Users|/home|/root|/private|/tmp)/[^\s]+|(?:bearer\s+|(?:api[_-]?key|password|secret|token)\s*[:=]\s*)[^\s]+|(?:sk-|ghp_|github_pat_)[a-z0-9_-]{8,})`)

func excerpt(text string) string {
	text = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, text)
	text = privateText.ReplaceAllString(strings.TrimSpace(text), "[已隐藏]")
	if r := []rune(text); len(r) > 800 {
		return string(r[:799]) + "…"
	}
	return text
}

func record(db *store.Store, id, turn, kind, text string) {
	if text = excerpt(text); text == "" {
		return
	}
	// Progress is best effort. An unavailable log must never terminate the
	// writer or cause it to repeat a command.
	_ = db.RecordEvent(id, turn, store.ProgressEvent{Kind: kind, Text: text, At: time.Now().UnixMilli()})
}

func (p *progressStream) flush(db *store.Store) {
	text := excerpt(strings.Join(p.parts, "\n"))
	if text != "" && text != p.last {
		record(db, p.thread, p.turn, "reasoning", text)
		p.last = text
	}
	p.changed = time.Time{}
}

func (p *progressStream) flushQuiet(db *store.Store) {
	if !p.changed.IsZero() && time.Since(p.changed) >= 750*time.Millisecond {
		p.flush(db)
	}
}

func (p *progressStream) observe(db *store.Store, e appserver.Event) {
	if e.TurnID == "" {
		return
	}
	emit := func(kind, text string) { record(db, e.ThreadID, e.TurnID, kind, text) }
	switch e.Method {
	case "turn/started":
		emit("started", "任务开始处理")
	case "turn/completed":
		if p.turn == e.TurnID {
			p.flush(db)
			*p = progressStream{}
		}
	case "turn/plan/updated":
		done, step := 0, ""
		for _, part := range e.Plan {
			switch part.Status {
			case "completed":
				done++
			case "inProgress":
				step = part.Step
			}
		}
		if len(e.Plan) > 0 {
			emit("plan", fmt.Sprintf("已完成 %d/%d 步 %s", done, len(e.Plan), step))
		}
	case "item/reasoning/summaryTextDelta":
		if e.ItemID == "" || e.SummaryIndex < 0 || e.SummaryIndex >= 32 || e.Delta == "" {
			return
		}
		if p.item != e.ItemID || p.turn != e.TurnID {
			p.flush(db)
			*p = progressStream{thread: e.ThreadID, turn: e.TurnID, item: e.ItemID}
		}
		for len(p.parts) <= e.SummaryIndex {
			p.parts = append(p.parts, "")
		}
		if len(p.parts[e.SummaryIndex]) < 4096 {
			p.parts[e.SummaryIndex] += e.Delta
			p.changed = time.Now()
		}
	case "item/started", "item/completed":
		completed := e.Method == "item/completed"
		switch e.Item.Type {
		case "reasoning":
			if !completed {
				return
			}
			if p.item == e.Item.ID && p.turn == e.TurnID {
				if len(e.Item.Summary) > 0 {
					p.parts = e.Item.Summary
				}
				p.flush(db)
				*p = progressStream{}
			} else {
				emit("reasoning", strings.Join(e.Item.Summary, "\n"))
			}
		case "agentMessage":
			if completed && e.Item.Phase == "commentary" {
				emit("commentary", e.Item.Text)
			}
		case "plan":
			if completed {
				emit("plan", e.Item.Text)
			}
		default:
			action := actions[e.Item.Type]
			if action == "" {
				return
			}
			if !completed {
				emit("action_started", "正在"+action)
				return
			}
			switch e.Item.Status {
			case "failed", "declined", "cancelled", "interrupted":
				emit("action_failed", action+"未成功")
			default:
				emit("action_finished", action+"已结束")
			}
		}
	}
}

var actions = map[string]string{
	"commandExecution": "执行命令", "fileChange": "修改文件", "mcpToolCall": "调用工具",
	"dynamicToolCall": "调用工具", "webSearch": "搜索网页", "collabAgentToolCall": "协作处理",
}

// Poll independently of the owner's Unix socket. Never hold it while waiting
// for a cursor to advance, or resume/restart a queue as a side effect.
func (s *session) progress(c command, v view, row store.State) (Object, error) {
	deadline := time.Now().Add(time.Duration(c.wait) * time.Second)
	d, err := s.selectDelivery(c, &v, &row)
	if err != nil {
		return nil, err
	}
	if d.CID == "" {
		return nil, userError("没有可查询的投递回执")
	}
	c.mid = d.CID
	refresh := time.Now().Add(3 * time.Second)
	for {
		cursor := max(int64(0), c.after)
		events := []store.ProgressEvent{}
		more := false
		if v.target != "" && v.progress != "rejected" && v.progress != "unconfirmed" {
			events, more, err = s.db.Events(c.id, v.target, c.after, c.op)
			if err != nil {
				return nil, err
			}
		}
		if len(events) > 0 {
			cursor = events[len(events)-1].Seq
		}
		out := Object{"message_id": d.CID, "progress": v.progress, "events": events, "cursor": cursor, "more": more}
		if v.target != "" {
			out["turn_id"] = v.target
		}
		switch {
		case len(events) > 0:
			out["status"] = "updated"
		case v.delivery != nil || v.progress == "completed" || v.progress == "failed" || v.progress == "interrupted" || v.progress == "rejected":
			out["status"] = "finished"
		case v.progress == "unconfirmed":
			out["status"] = "unconfirmed"
		case c.wait == 0:
			out["status"] = "no_update"
		case time.Until(deadline) <= 0:
			out["status"] = "timeout"
		default:
			time.Sleep(min(250*time.Millisecond, time.Until(deadline)))
			if time.Now().After(refresh) && time.Until(deadline) > 0 {
				s.client.Deadline = deadline
				t, _, e := s.target(c.id)
				if e == nil {
					v, e = s.inspect(t, row)
				}
				if e != nil && !errors.Is(e, appserver.ErrTimeout) {
					return nil, e
				}
				if e != nil {
					out["status"] = "timeout"
					return out, nil
				}
				if _, err = s.selectDelivery(c, &v, &row); err != nil {
					return nil, err
				}
				refresh = time.Now().Add(3 * time.Second)
			} else {
				// The writer reconciles new turn IDs and terminal states even
				// when we started waiting before the queued task ran.
				latest, err := s.db.Delivery(c.id, c.mid)
				if err != nil {
					return nil, err
				}
				if latest.Status != d.Status || latest.Turn != d.Turn {
					d = latest
					v.target, v.progress = d.Turn, d.Status
				}
			}
			continue
		}
		return out, nil
	}
}
