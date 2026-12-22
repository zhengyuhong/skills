package relay

import (
	"cmp"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
)

type project struct {
	raw       json.RawMessage   // Preserve additional server fields in project list and rpc project/list.
	ID        string            `json:"id"`
	Name      string            `json:"name"`
	Roots     []json.RawMessage `json:"roots"`
	CreatedAt int64             `json:"createdAt"`
}

func pages[T any](s *session, method string, params Object) ([]T, error) {
	all := []T{}
	params["limit"] = 50
	params["cursor"] = nil
	for range 100 {
		var p struct {
			Data       []T
			NextCursor *string
		}
		if err := s.client.Call(method, params, &p); err != nil {
			return nil, err
		}
		if p.Data == nil {
			return nil, userError("目录格式异常")
		}
		all = append(all, p.Data...)
		if p.NextCursor == nil || *p.NextCursor == "" {
			return all, nil
		}
		params["cursor"] = *p.NextCursor
	}
	return nil, userError("目录分页不完整")
}

func (s *session) projects() ([]json.RawMessage, error) {
	// All three directory commands must agree about user-facing project numbers.
	ps, err := s.groups()
	if err != nil {
		return nil, err
	}
	raw := make([]json.RawMessage, len(ps))
	for i, p := range ps {
		raw[i] = p.raw
	}
	return raw, nil
}

func (s *session) groups() ([]project, error) {
	raw, err := pages[json.RawMessage](s, "project/list", Object{})
	if err != nil {
		return nil, err
	}
	return orderProjects(raw)
}

func orderProjects(raw []json.RawMessage) ([]project, error) {
	ps := make([]project, len(raw))
	for i, r := range raw {
		if err := json.Unmarshal(r, &ps[i]); err != nil {
			return nil, err
		}
		ps[i].raw = r
	}
	slices.SortFunc(ps, func(a, b project) int { return cmp.Or(cmp.Compare(a.CreatedAt, b.CreatedAt), cmp.Compare(a.ID, b.ID)) })
	return ps, nil
}

func rootPath(raw json.RawMessage) string {
	var r struct{ Path string }
	if json.Unmarshal(raw, &r) != nil {
		return ""
	}
	return r.Path
}

func canonical(path string) string {
	if p, err := filepath.EvalSymlinks(path); err == nil {
		return p
	}
	return path
}

func (s *session) root(id string, index int) (string, error) {
	groups, err := s.groups()
	if err != nil {
		return "", err
	}
	var matches []project
	for _, p := range groups {
		if p.ID == id {
			matches = append(matches, p)
		}
	}
	if len(matches) != 1 {
		return "", userError("项目不存在或有歧义")
	}
	roots := matches[0].Roots
	if index == 0 {
		if len(roots) != 1 {
			return "", userError("请指定项目根目录序号")
		}
		index = 1
	}
	if index < 1 || index > len(roots) {
		return "", userError("项目根目录不可用")
	}
	path := rootPath(roots[index-1])
	if st, err := os.Stat(path); err != nil || !st.IsDir() || !filepath.IsAbs(path) {
		return "", userError("项目根目录不可用")
	}
	return path, nil
}
