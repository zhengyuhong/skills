package relay

import (
	"cmp"
	"encoding/json"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"codex-relay/internal/store"
)

type thread struct {
	store.Summary
	Ephemeral                          *bool
	ParentThreadID, AttachedToThreadID *string
	Turns                              []json.RawMessage
	Status                             struct{ Type string }
	raw                                json.RawMessage
}

func (t thread) main() bool {
	return t.Ephemeral != nil && !*t.Ephemeral && t.ParentThreadID == nil && t.AttachedToThreadID == nil
}

func order(a, b store.Summary) int {
	return cmp.Or(cmp.Compare(a.CreatedAt, b.CreatedAt), cmp.Compare(a.ID, b.ID))
}

func (s *session) threads(id string) ([]store.Summary, error) {
	params := Object{"archived": false, "currentAccountOnly": true, "useStateDbOnly": true, "sourceKinds": []string{"cli", "vscode", "appServer", "exec"}}
	if id != "" {
		params["includedThreadIds"] = []string{id}
	}
	rows, err := pages[thread](s, "thread/list", params)
	if err != nil {
		return nil, err
	}
	ts := []store.Summary{}
	for _, t := range rows {
		if t.main() {
			if !store.Valid(t.ID) {
				return nil, userError("目标标识无效")
			}
			ts = append(ts, t.Summary)
		}
	}
	slices.SortFunc(ts, order)
	return ts, nil
}

// Count after resolving project roots and including newly created empty threads.
// Keep the full directory order without exposing paths or session titles.
func projectView(groups []project, ts []store.Summary, labelsUnavailable bool) Object {
	counts := make(map[string]int)
	for _, t := range ts {
		if t.ProjectID != nil {
			counts[*t.ProjectID]++
		}
	}
	rows := make([]Object, 0, len(groups))
	ungrouped := len(ts)
	for i, p := range groups {
		n := counts[p.ID]
		ungrouped -= n
		rows = append(rows, Object{
			"number": i + 1, "id": p.ID, "name": p.Name,
			"root_count": len(p.Roots), "session_count": n,
		})
	}
	return Object{
		"projects": rows, "project_count": len(rows), "session_count": len(ts),
		"ungrouped_count": ungrouped, "labels_unavailable": labelsUnavailable,
	}
}

func (s *session) directory(projectsOnly bool) (Object, error) {
	ts, err := s.threads("")
	if err != nil {
		return nil, err
	}
	groups, labelsErr := s.groups()
	owners := map[string]*string{}
	for _, p := range groups {
		for _, r := range p.Roots {
			path := canonical(rootPath(r))
			if owner, ok := owners[path]; ok && (owner == nil || *owner != p.ID) {
				owners[path] = nil
			} else {
				owners[path] = &p.ID
			}
		}
	}

	listed := map[string]bool{}
	for _, t := range ts {
		listed[t.ID] = true
	}
	extras, err := s.db.Candidates()
	if err != nil {
		return nil, err
	}
	for _, e := range extras {
		if !listed[e.ID] {
			ts = append(ts, e)
		}
	}
	slices.SortFunc(ts, order)
	for i := range ts {
		if ts[i].ProjectID == nil {
			ts[i].ProjectID = owners[canonical(ts[i].Cwd)]
		}
	}
	if projectsOnly {
		return projectView(groups, ts, labelsErr != nil), nil
	}

	projects := make([]Object, 0, len(groups))
	for _, p := range groups {
		projects = append(projects, Object{"id": p.ID, "name": p.Name, "roots": p.Roots})
	}
	type entry struct {
		store.Summary
		Verify bool `json:"verify"`
	}
	sessions := []entry{}
	for _, t := range ts {
		sessions = append(sessions, entry{t, !listed[t.ID]})
	}
	return Object{"projects": projects, "sessions": sessions, "labels_unavailable": labelsErr != nil}, nil
}

func (s *session) read(id string) (thread, error) {
	var result struct{ Thread json.RawMessage }
	var t thread
	if err := s.client.Call("thread/read", Object{"threadId": id, "includeTurns": true}, &result); err != nil {
		return t, err
	}
	if json.Unmarshal(result.Thread, &t) != nil || t.ID != id || !t.main() || t.Turns == nil {
		return t, userError("会话或历史不符")
	}
	t.raw = result.Thread
	return t, nil
}

func equal(a, b *string) bool { return a == b || a != nil && b != nil && *a == *b }

const indexing = userError("空会话首条消息尚未进入当前账户目录，请稍后查收")

func matchesFirst(t thread, receipt *store.Receipt) bool {
	if len(t.Turns) != 1 || receipt == nil {
		return false
	}
	var first turn
	return json.Unmarshal(t.Turns[0], &first) == nil && first.matches(receipt.CID)
}

func (s *session) target(id string) (thread, bool, error) {
	ts, err := s.threads(id)
	if err != nil {
		return thread{}, false, err
	}
	listed := slices.ContainsFunc(ts, func(t store.Summary) bool { return t.ID == id })
	var e *store.Summary
	var receipt *store.Receipt
	if !listed {
		row, err := s.db.Load(id, nil)
		if err != nil {
			return thread{}, false, err
		}
		e = row.Empty
		receipt = row.Receipt
		if e == nil {
			return thread{}, false, userError("会话不在当前账户目录中")
		}
	}
	t, err := s.read(id)
	if err != nil {
		return t, false, err
	}
	if e != nil && (!equal(t.ProjectID, e.ProjectID) || !equal(t.Name, e.Name) || canonical(t.Cwd) != canonical(e.Cwd)) {
		return t, false, userError("空会话已变化，请刷新目录")
	}
	if e != nil && len(t.Turns) > 0 {
		// A fresh thread may be readable before it is indexed for the current
		// account. Never authorize on the local record alone once it has turns.
		if matchesFirst(t, receipt) {
			return thread{}, false, indexing
		}
		return thread{}, false, userError("空会话已变化，请刷新目录")
	}
	return t, listed, nil
}

func (s *session) create(c command) (Object, error) {
	if utf8.RuneCountInString(c.text) > 120 || strings.IndexFunc(c.text, unicode.IsControl) >= 0 {
		return nil, userError("标题最多 120 字，不能含控制字符")
	}
	cwd, err := s.root(c.id, c.root)
	if err != nil {
		return nil, err
	}
	var start struct{ Thread thread }
	if err = s.client.Call("thread/start", Object{"projectId": c.id, "cwd": cwd, "ephemeral": false}, &start); err != nil {
		return nil, err
	}
	t := start.Thread
	if !store.Valid(t.ID) || !t.main() || !equal(t.ProjectID, &c.id) || canonical(t.Cwd) != canonical(cwd) {
		return nil, userError("新会话归属不符，勿重建")
	}
	// Naming and readback must happen before this connection closes.
	if err = s.client.Call("thread/name/set", Object{"threadId": t.ID, "name": c.text}, nil); err != nil {
		return nil, err
	}
	saved, err := s.read(t.ID)
	if err != nil || !equal(saved.Name, &c.text) || !equal(saved.ProjectID, &c.id) || canonical(saved.Cwd) != canonical(cwd) || len(saved.Turns) != 0 {
		return nil, userError("未核实新会话，勿重建")
	}
	if err = s.db.Save(t.ID, store.State{Empty: &saved.Summary}); err != nil {
		return nil, err
	}
	return Object{"id": saved.ID, "name": saved.Name, "projectId": saved.ProjectID, "cwd": saved.Cwd, "createdAt": saved.CreatedAt}, nil
}
