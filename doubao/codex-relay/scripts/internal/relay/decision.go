package relay

import "codex-relay/internal/store"

func checkDecision(row *store.State, v view) {
	if q := row.Question; q != nil && (q.Expires <= now() || q.Binding != v.binding) {
		row.Question = nil
		row.ReviewRequired = true
	}
}

func decision(q *store.Question) Object {
	result := Object{"status": "decision", "kind": q.Kind, "token": q.Token, "binding": q.Binding, "expires": q.Expires, "text": q.Text}
	if q.Mode != "" {
		result["mode"] = q.Mode
	}
	if q.TurnID != "" {
		result["turn_id"] = q.TurnID
	}
	if q.Ref != "" {
		result["ref"] = q.Ref
	}
	return result
}

func stage(c command, row *store.State, v view) (Object, error) {
	q := &store.Question{Kind: c.op, Mode: c.mode, TurnID: c.turn, Token: uuid(), Binding: v.binding, Expires: now() + 1800, Text: c.text}
	switch c.op {
	case "revise":
		prev := row.Question
		if prev == nil || prev.Token != c.key {
			return nil, userError("请重新核实草稿")
		}
		q.Ref = prev.Ref
		q.Kind = "draft"
		if prev.Kind == "prepare" {
			q.Kind = "prepare"
		}
	case "prepare":
	case "bind", "draft":
		if v.current == nil || *v.current != c.key || v.latest == nil || v.latest.Text == nil || *v.latest.Text == "" {
			return nil, userError("原回复已变化")
		}
		q.Ref = c.key
		if c.op == "bind" {
			q.Text = *v.latest.Text
		}
	default:
		return nil, userError("无效的投递")
	}
	row.Question = q
	row.ReviewRequired = false
	return decision(q), nil
}

func resolve(c command, q *store.Question) (string, error) {
	if q == nil || c.key == "" || c.key != q.Token || q.Expires <= now() {
		return "", userError("令牌不符、已处理或已过期")
	}
	if q.Kind == "bind" {
		if c.op == "cancel" {
			return "取消上一条回复询问的操作，请勿执行。", nil
		}
		return "确认上一条回复询问的操作，仅限原范围，保留系统审批。", nil
	}
	if c.op == "cancel" {
		return "", nil
	}
	if q.Kind == "prepare" {
		return "用户已明确确认以下范围，保留系统审批。\n" + q.Text, nil
	}
	if q.Kind != "draft" || q.Text == "" {
		return "", userError("无效的投递")
	}
	return q.Text, nil
}
