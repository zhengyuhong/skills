package relay

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"time"

	"codex-relay/internal/appserver"
	"codex-relay/internal/store"
)

type session struct {
	client  *appserver.Client
	db      *store.Store
	account string
	owned   bool
}

func now() float64 { return float64(time.Now().UnixMilli()) / 1000 }

func uuid() string {
	var b [16]byte
	rand.Read(b[:])
	b[6] = b[6]&15 | 64
	b[8] = b[8]&63 | 128
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}

func digest(b []byte) string { return fmt.Sprintf("%x", sha256.Sum256(b)) }

// Match JSON.stringify on strings, including HTML characters and U+2028/2029.
// Literal backslashes in user text must remain escaped.
func js(v any) []byte {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		panic(err)
	}
	b := bytes.TrimSuffix(buf.Bytes(), []byte{'\n'})
	if !bytes.Contains(b, []byte(`\u202`)) {
		return b
	}
	out := make([]byte, 0, len(b))
	for len(b) > 0 {
		if b[0] == '\\' && len(b) >= 2 {
			switch {
			case bytes.HasPrefix(b, []byte(`\u2028`)):
				out = append(out, "\u2028"...)
				b = b[6:]
			case bytes.HasPrefix(b, []byte(`\u2029`)):
				out = append(out, "\u2029"...)
				b = b[6:]
			default:
				out = append(out, b[:2]...)
				b = b[2:]
			}
		} else {
			out = append(out, b[0])
			b = b[1:]
		}
	}
	return out
}

func open(expected string) (*session, error) {
	client, err := appserver.Open()
	if err != nil {
		return nil, userError("无法连接 Codex App Server，请检查 Codex CLI")
	}
	var result struct {
		Account            *struct{ Type, Email *string }
		UserID             *string
		WorkspaceRouting   struct{ ChatGPTAccountID *string }
		RequiresOpenAIAuth *bool
	}
	if err = client.Call("account/read", Object{"refreshToken": false}, &result); err != nil {
		client.Close()
		return nil, err
	}
	var kind *string
	if a := result.Account; a != nil {
		kind = a.Type
		if result.UserID == nil && kind != nil && *kind == "chatgpt" {
			result.UserID = a.Email
		}
	} else if result.RequiresOpenAIAuth == nil || *result.RequiresOpenAIAuth {
		client.Close()
		return nil, userError("请先登录 Codex")
	}
	account := digest(append(js([]*string{kind, result.UserID, result.WorkspaceRouting.ChatGPTAccountID}), '\n'))
	if expected != "" && account != expected {
		client.Close()
		return nil, userError("账户已切换，勿重发")
	}
	db, err := store.Open(account)
	if err != nil {
		client.Close()
		return nil, err
	}
	return &session{client: client, db: db, account: account}, nil
}

func (s *session) run(c command) (Object, error) {
	switch c.op {
	case "project":
		p, err := s.projects()
		return Object{"projects": p}, err
	case "thread":
		return s.directory(c.projectsOnly)
	case "create":
		return s.create(c)
	case "rpc":
		switch c.rpc {
		case "project/list":
			p, err := s.projects()
			return Object{"projects": p}, err
		case "thread/list":
			ts, err := s.threads("")
			if c.id != "" {
				filtered := ts[:0]
				for _, t := range ts {
					if t.ProjectID != nil && *t.ProjectID == c.id {
						filtered = append(filtered, t)
					}
				}
				ts = filtered
			}
			return Object{"data": ts}, err
		case "thread/read", "thread/queue/list":
			t, _, err := s.target(c.id)
			if err != nil {
				return nil, err
			}
			if c.rpc == "thread/read" {
				return Object{"thread": t.raw}, nil
			}
			q, err := s.queue(c.id)
			return Object{"data": q}, err
		}
	}
	return s.operate(c)
}
