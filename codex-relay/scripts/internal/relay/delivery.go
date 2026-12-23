package relay

import (
	"encoding/json"
	"errors"

	"codex-relay/internal/appserver"
	"codex-relay/internal/store"
)

func (s *session) operate(c command) (Object, error) {
	id := c.id
	t, listed, err := s.target(id)
	if err != nil {
		return nil, err
	}
	if c.op == "timeline" {
		return s.readTimeline(t, c)
	}
	var baseline *string
	for i := len(t.Turns) - 1; i >= 0; i-- {
		var x turn
		if json.Unmarshal(t.Turns[i], &x) != nil {
			return nil, userError("会话或历史不符")
		}
		if x.final() {
			baseline = &x.ID
			break
		}
	}
	row, err := s.db.Load(id, baseline)
	if err != nil {
		return nil, err
	}
	if listed {
		row.Empty = nil
	}
	save := func(out Object, e error) (Object, error) {
		if e != nil {
			return nil, e
		}
		return out, s.db.Save(id, row)
	}
	if c.op == "enter" {
		page, err := timeline(t, c)
		if err != nil {
			return nil, err
		}
		out := Object{"id": id, "name": t.Name, "projectId": t.ProjectID, "timeline": page}
		if row.ReviewRequired {
			out["review_required"] = true
		}
		return save(out, nil)
	}
	v, err := s.inspect(t, row)
	if err != nil {
		return nil, err
	}
	switch c.op {
	case "progress", "events", "reasoning":
		return s.progress(c, v, row)
	}
	if c.op == "wait" {
		d, e := s.selectDelivery(c, &v, &row)
		if e != nil {
			return nil, e
		}
		if d.CID == "" {
			return nil, userError("没有可等待的回执")
		}
		// Only an explicit wait can reattach to a known native submission.
		if v.seen[d.CID].Status == "queued" {
			if e = s.recoverQueue(id, d); e != nil {
				return nil, e
			}
		}
		return Object{"status": "waiting", "progress": v.progress, "message_id": d.CID, "account": s.account}, nil
	}
	if c.op == "pending" {
		return pending(v), nil
	}
	checkDecision(&row, v)
	switch c.op {
	case "status":
		out, e := s.status(c, v, &row)
		if e != nil || out["ack_token"] == nil && !row.ReviewRequired && row.Rev > 0 {
			return out, e
		}
		return save(out, nil)
	case "question", "latest", "replay", "unread", "ack":
		return save(query(c, v, &row))
	case "approve", "cancel":
		c.text, err = resolve(c, row.Question)
		if err != nil {
			return nil, err
		}
		if c.text == "" {
			row.Question = nil
			return save(Object{"status": "cancelled"}, nil)
		}
		c.mode, c.turn = row.Question.Mode, row.Question.TurnID
		if c.mode == "" {
			c.mode = "send"
		}
	case "revise":
		if q := row.Question; q != nil {
			c.mode, c.turn = q.Mode, q.TurnID
		}
	default:
		if row.Question != nil {
			return nil, userError("请先核实待决事项")
		}
	}
	if c.mode == "steer" {
		if v.active == "" || v.active != c.turn {
			return nil, userError("原轮次已结束或已切换，未补充，也未排队")
		}
		if !s.owned {
			return nil, userError("当前轮次由其他连接持有，无法补充，未改为排队")
		}
	}
	if v.progress == "unconfirmed" && row.Receipt != nil {
		return nil, userError("前次投递未核实，请查进度，勿重发")
	}
	switch c.op {
	case "prepare", "revise", "draft", "bind":
		if v.busy && c.mode != "steer" && c.mode != "queue" {
			return nil, userError("请明确确认补充或排队模式")
		}
		return save(stage(c, &row, v))
	case "approve", "cancel":
		if v.busy && c.mode == "send" {
			return nil, userError("会话已变化，请重新确认")
		}
	case "send", "steer", "queue":
	default:
		return nil, userError("无效的投递")
	}
	if row.ReviewRequired {
		return nil, userError("原确认已失效，请重新暂存并核实范围")
	}
	d := store.Delivery{Receipt: store.Receipt{CID: uuid(), Hash: digest(js(c.text)), At: now()}, Mode: c.mode, Target: v.active}
	if c.mode == "steer" {
		d.Turn = c.turn
		d.Parent = v.parent
	}
	if c.op != "approve" && c.op != "cancel" {
		prior, e := s.db.Duplicate(id, d)
		if e != nil {
			return nil, e
		}
		if prior.CID != "" {
			return Object{"status": "duplicate", "progress": prior.Status, "message_id": prior.CID}, nil
		}
	}
	return s.submit(c, row, v, d)
}

// One owner serializes writes for a thread. Even when an external client
// holds the writer, Codex accepts native queue submissions from other clients.
func (s *session) submit(c command, row store.State, v view, d store.Delivery) (Object, error) {
	id := c.id
	err := s.db.Reserve(id, &row, func() error {
		if e := s.resume(id); e != nil {
			return e
		}
		t, e := s.read(id)
		if e != nil {
			return e
		}
		current, e := s.snapshot(t, row)
		if e != nil {
			return e
		}
		if c.mode == "steer" && (!s.owned || current.active != c.turn) {
			return userError("原轮次已变化，未补充")
		}
		if q := row.Question; q != nil {
			if q.Expires <= now() || current.binding != q.Binding {
				return userError("确认已过期或会话已变化")
			}
			if q.Ref != "" {
				row.Answered = q.Ref
				row.Played = nil
			}
			row.Question = nil
		}
		// Keep the original focus when explicitly supplementing or queueing.
		if row.Receipt == nil || c.mode != "steer" && !v.busy {
			row.Receipt = &d.Receipt
		}
		return nil
	}, &d)
	if err != nil {
		return nil, err
	}
	params := Object{"threadId": id, "clientUserMessageId": d.CID, "input": []Object{{"type": "text", "text": c.text, "text_elements": []string{}}}}
	out := Object{"message_id": d.CID, "mode": d.Mode, "account": s.account}
	uncertain := func() (Object, error) {
		out["status"] = "unconfirmed"
		out["error"] = "投递未核实，请按原回执查进度，勿重发"
		return out, nil
	}
	if c.mode == "steer" {
		params["expectedTurnId"] = c.turn
		var r struct{ TurnID string }
		err = s.client.Call("turn/steer", params, &r)
		var rejected appserver.CallError
		if errors.As(err, &rejected) {
			if e := s.db.Mark(id, d.CID, "rejected", ""); e != nil {
				return nil, e
			}
			return nil, userError("Codex 已拒绝补充，请核对原轮次，未改为排队")
		}
		if err != nil || r.TurnID != d.Turn {
			return uncertain()
		}
		out["turn_id"] = d.Turn
		out["parent_message_id"] = d.Parent
		out["status"] = "accepted"
		if e := s.db.Mark(id, d.CID, "accepted", ""); e != nil {
			return uncertain()
		}
		return out, nil
	}
	var r struct {
		QueuedSubmission struct{ ID, ClientUserMessageID string }
	}
	err = s.client.Call("thread/queue/add", params, &r)
	if err != nil || r.QueuedSubmission.ClientUserMessageID != d.CID {
		return uncertain()
	}
	out["status"] = "queued"
	out["queue_id"] = r.QueuedSubmission.ID
	if e := s.db.Mark(id, d.CID, "queued", r.QueuedSubmission.ID); e != nil {
		return uncertain()
	}
	if q, e := s.queue(id); e == nil {
		for i, b := range q {
			var item struct{ ClientUserMessageID string }
			if json.Unmarshal(b, &item) == nil && item.ClientUserMessageID == d.CID {
				out["position"] = i + 1
			}
		}
	}
	return out, nil
}

// Codex can leave a queue paused after an interrupted turn. Only start the
// exact, already authorized head queued behind that turn. Never submit again
// or move a later item ahead of the native queue.
func (s *session) recoverQueue(id string, d store.Delivery) error {
	if err := s.resume(id); err != nil || !s.owned {
		return err
	}
	if d.Queue == "" || d.Target == "" {
		return nil
	}
	t, err := s.read(id)
	if err != nil || t.Status.Type != "idle" {
		return err
	}
	v, err := s.snapshot(t, store.State{})
	if err != nil || v.active != "" || v.latest == nil || v.latest.Ref != d.Target || v.latest.Status != "interrupted" {
		return err
	}
	if len(v.pending) == 0 || v.pending[0] != d.CID || v.seen[d.CID].Queue != d.Queue {
		return nil
	}
	return s.client.Call("thread/queue/start", Object{"threadId": id, "queuedSubmissionId": d.Queue}, nil)
}

func (s *session) resume(id string) error {
	if s.owned {
		return nil
	}
	var result struct{ Thread thread }
	err := s.client.Call("thread/resume", Object{"threadId": id, "excludeTurns": true}, &result)
	if errors.Is(err, appserver.ErrWriter) {
		return nil
	}
	if err != nil {
		return err
	}
	if result.Thread.ID != id {
		return userError("恢复目标不符")
	}
	s.owned = true
	return nil
}
