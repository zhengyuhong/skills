package relay

import (
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"codex-relay/internal/store"
)

type turn struct {
	ID, Status  string
	CompletedAt float64
	Items       []struct{ Type, ClientID, Phase, Text string }
}

func (t turn) final() bool {
	return t.Status == "completed" || t.Status == "failed" || t.Status == "interrupted" && t.CompletedAt > 0
}

func (t turn) matches(cid string) bool {
	for _, i := range t.Items {
		if i.Type == "userMessage" && i.ClientID == cid {
			return true
		}
	}
	return false
}

type reply struct {
	Ref    string  `json:"ref"`
	Status string  `json:"status"`
	Text   *string `json:"text"`
}

func (t turn) reply() reply {
	r := reply{Ref: t.ID, Status: t.Status}
	switch t.Status {
	case "failed":
		x := "处理失败"
		r.Text = &x
	case "interrupted":
		x := "任务已中断"
		r.Text = &x
	default:
		for _, i := range t.Items {
			if i.Type == "agentMessage" && (i.Phase == "" || i.Phase == "final_answer") {
				r.Text = &i.Text
			}
		}
	}
	return r
}

type view struct {
	progress, binding      string
	busy                   bool
	active, parent, target string
	pending                []string
	seen                   map[string]store.Observation
	replies                []reply
	latest, delivery       *reply
	current                *string
}

func (s *session) queue(id string) ([]json.RawMessage, error) {
	return pages[json.RawMessage](s, "thread/queue/list", Object{"threadId": id})
}

func (s *session) inspect(t thread, row store.State) (view, error) {
	v, err := s.snapshot(t, row)
	if err == nil {
		err = s.db.Reconcile(t.ID, v.seen)
	}
	return v, err
}

// snapshot is also called inside a reservation, so it must never use SQLite.
func (s *session) snapshot(t thread, row store.State) (view, error) {
	q, err := s.queue(t.ID)
	if err != nil {
		return view{}, err
	}
	pending := []string{}
	ids := map[string]string{}
	for _, raw := range q {
		var item struct{ ID, ClientUserMessageID string }
		if json.Unmarshal(raw, &item) != nil || item.ClientUserMessageID == "" {
			return view{}, userError("队列格式异常")
		}
		pending = append(pending, item.ClientUserMessageID)
		ids[item.ClientUserMessageID] = item.ID
	}
	v, err := inspect(t, pending, row)
	if err != nil {
		return v, err
	}
	for cid, qid := range ids {
		if _, found := v.seen[cid]; !found {
			v.seen[cid] = store.Observation{Status: "queued", Queue: qid}
		}
	}
	return v, nil
}

func inspect(t thread, pending []string, row store.State) (view, error) {
	v := view{progress: "empty", replies: []reply{}, pending: pending, seen: map[string]store.Observation{}}
	var tail json.RawMessage
	var last turn
	for _, raw := range t.Turns {
		var x turn
		if json.Unmarshal(raw, &x) != nil || x.ID == "" {
			return view{}, userError("会话或历史不符")
		}
		tail, last = raw, x
		o := store.Observation{Turn: x.ID, Status: "consumed"}
		if x.final() {
			r := x.reply()
			v.latest = &r
			v.replies = append(v.replies, r)
			o.Status = x.Status
			o.CompletedAt = x.CompletedAt
			if o.CompletedAt == 0 {
				o.CompletedAt = now()
			}
		} else if x.Status == "inProgress" {
			o.Status = "processing"
		}
		for _, i := range x.Items {
			if i.Type != "userMessage" || i.ClientID == "" {
				continue
			}
			if _, ok := v.seen[i.ClientID]; ok {
				return view{}, userError("投递回执冲突")
			}
			v.seen[i.ClientID] = o
			if row.Receipt != nil && i.ClientID == row.Receipt.CID {
				v.target = x.ID
				v.progress = o.Status
				if x.final() {
					v.delivery = v.latest
				}
			}
		}
	}
	if tail != nil && !last.final() {
		// A separate stdio reader can report interrupted with no completion time.
		// Only the writer may decide whether this candidate is steerable.
		v.active = last.ID
		for _, i := range last.Items {
			if i.Type == "userMessage" {
				v.parent = i.ClientID
				break
			}
		}
	}
	if row.Receipt == nil {
		if len(pending) > 0 {
			v.progress = "queued"
		} else if tail != nil {
			v.progress = last.Status
		}
	} else if v.target == "" {
		v.progress = "unconfirmed"
		if slices.Contains(pending, row.Receipt.CID) {
			v.progress = "queued"
		}
	}
	v.busy = len(pending) > 0 || tail != nil && !last.final() || row.Receipt != nil && v.delivery == nil
	if last.Status == "completed" && last.ID != row.Answered {
		v.current = &last.ID
	}
	// Keep the entire turn in protocol order, including fields unknown to Go.
	v.binding = digest(js([]any{t.ID, tail, pending}))
	return v, nil
}

func query(c command, v view, row *store.State) (Object, error) {
	if row.Question != nil && c.op != "ack" && c.op != "replay" {
		return decision(row.Question), nil
	}
	out := Object{"progress": v.progress, "current_ref": v.current}
	if row.Receipt != nil {
		out["message_id"] = row.Receipt.CID
	}
	if v.target != "" {
		out["turn_id"] = v.target
	}
	if v.active != "" {
		out["active_turn_id"] = v.active
	}
	if row.ReviewRequired {
		out["review_required"] = true
	}
	switch c.op {
	case "latest", "question":
		out["latest"] = v.latest
		return out, nil
	case "replay":
		for _, r := range v.replies {
			if r.Ref == c.key {
				out["reply"] = r
				return out, nil
			}
		}
		return nil, userError("无法定位原回复")
	}
	start := 0
	if row.Ack != nil {
		start = slices.IndexFunc(v.replies, func(r reply) bool { return r.Ref == *row.Ack }) + 1
		if start == 0 {
			return nil, userError("已读位置发生变化")
		}
	}
	unread := []reply{}
	for _, r := range v.replies[start:] {
		if r.Ref != row.Answered {
			unread = append(unread, r)
		}
	}
	if c.op == "ack" {
		p := row.Played
		if p == nil || p.Token != c.key || !equal(p.Base, row.Ack) || !slices.ContainsFunc(unread, func(r reply) bool { return r.Ref == p.End }) {
			return nil, userError("已读令牌已失效")
		}
		row.Ack = &p.End
		row.Played = nil
		return Object{"status": "heard"}, nil
	}
	batch := unread[:min(5, len(unread))]
	end := ""
	if c.op == "unread" {
		out["replies"] = batch
		out["more"] = len(unread) > 5
		if len(batch) > 0 {
			end = batch[len(batch)-1].Ref
		}
	} else {
		out["delivery"] = v.delivery
		if v.delivery != nil && len(batch) > 0 && batch[0].Ref == v.delivery.Ref {
			end = v.delivery.Ref
		}
	}
	if end != "" {
		row.Played = &store.Played{Base: row.Ack, End: end, Token: uuid()}
		out["ack_token"] = row.Played.Token
	}
	return out, nil
}

func pending(v view) Object {
	tasks := make([]Object, 0, len(v.pending))
	for i, cid := range v.pending {
		tasks = append(tasks, Object{"message_id": cid, "position": i + 1, "queue_id": v.seen[cid].Queue})
	}
	out := Object{"queued": tasks, "count": len(tasks), "active_turn_id": nil}
	if v.active != "" {
		out["active_turn_id"] = v.active
		out["active_message_id"] = v.parent
	}
	return out
}

func (s *session) selectDelivery(c command, v *view, row *store.State) (store.Delivery, error) {
	cid := c.mid
	if cid == "" && v.parent != "" {
		if _, err := s.db.Delivery(c.id, v.parent); err == nil {
			cid = v.parent
		} else if !errors.Is(err, sql.ErrNoRows) {
			return store.Delivery{}, err
		}
	}
	if cid == "" && row.Receipt != nil {
		cid = row.Receipt.CID
	}
	if cid == "" {
		return store.Delivery{}, nil
	}
	d, err := s.db.Delivery(c.id, cid)
	if errors.Is(err, sql.ErrNoRows) {
		return d, userError("该会话没有此投递回执")
	}
	if err != nil {
		return d, err
	}
	v.delivery = nil
	v.target = d.Turn
	v.progress = d.Status
	if o, ok := v.seen[cid]; ok {
		if o.Status != "consumed" || d.Status != "processing" {
			v.progress = o.Status
		}
		v.target = o.Turn
	}
	if v.target != "" {
		for i := range v.replies {
			if v.replies[i].Ref == v.target {
				// An accepted steer shares its turn's result. A lost reply without
				// evidence of acceptance must remain unconfirmed.
				if v.progress != "unconfirmed" && v.progress != "rejected" {
					v.delivery = &v.replies[i]
					v.progress = v.delivery.Status
				}
				break
			}
		}
	}
	return d, nil
}

func (s *session) status(c command, v view, row *store.State) (Object, error) {
	d, err := s.selectDelivery(c, &v, row)
	if err != nil {
		return nil, err
	}
	out, err := query(command{op: "status"}, v, row)
	if err != nil {
		return nil, err
	}
	if d.CID != "" {
		out["message_id"] = d.CID
		out["mode"] = d.Mode
		// Include the gaps between separate waits, even across client processes.
		if elapsed := time.Now().UnixMilli() - int64(d.At*1000); c.wait > 0 && d.At > 0 && elapsed >= 0 {
			out["elapsed_since_send_ms"] = elapsed
		}
	}
	if d.Parent != "" {
		out["parent_message_id"] = d.Parent
	}
	return out, nil
}

// Bind a waiter once. Appending another delivery does not change its target.
func (s *session) follow(c command, progress string) (Object, error) {
	deadline := time.Now().Add(time.Duration(c.wait) * time.Second)
	s.client.Deadline = deadline
	var last Object
	for {
		t, _, err := s.target(c.id)
		if err == nil {
			row, e := s.db.Load(c.id, nil)
			if e != nil {
				return nil, e
			}
			v, e := s.inspect(t, row)
			if e == nil {
				d, e := s.selectDelivery(c, &v, &row)
				if e != nil {
					return nil, e
				}
				if d.CID == "" {
					return nil, userError("没有可等待的回执")
				}
				c.mid = d.CID
				if v.progress != "unconfirmed" {
					progress = v.progress
				}
				last = Object{"message_id": c.mid, "mode": d.Mode}
				if v.target != "" {
					last["turn_id"] = v.target
				}
				if v.active != "" {
					last["active_turn_id"] = v.active
				}
				// An interrupted predecessor can leave the native queue paused.
				// An explicit "message wait" is required to restart it.
				if c.op == "status" && v.progress == "queued" && v.active == "" &&
					v.latest != nil && v.latest.Status == "interrupted" && t.Status.Type != "active" {
					last["status"] = "paused"
					last["progress"] = v.progress
					return last, nil
				}
				if v.delivery != nil || v.progress == "rejected" ||
					c.op == "status" && (v.progress == "unconfirmed" || row.Question != nil || row.ReviewRequired) {
					checkDecision(&row, v)
					out, e := s.status(c, v, &row)
					if e != nil {
						return nil, e
					}
					if out["ack_token"] == nil {
						return out, nil
					}
					if e = s.db.Save(c.id, row); !errors.Is(e, store.ErrConflict) {
						return out, e
					}
				}
			} else {
				err = e
			}
		}
		if err != nil && err != indexing && time.Until(deadline) > 10*time.Millisecond {
			return nil, err
		}
		left := time.Until(deadline)
		if left <= 100*time.Millisecond {
			break
		}
		poll := 5 * time.Second
		if c.wait <= 5 || err == indexing {
			poll = 300 * time.Millisecond
		}
		time.Sleep(min(poll, left-80*time.Millisecond))
	}
	if last == nil {
		last = Object{"message_id": c.mid}
	}
	last["status"] = "timeout"
	last["progress"] = progress
	last["continue_wait"] = progress == "queued" || progress == "consumed" || progress == "processing"
	return last, nil
}
