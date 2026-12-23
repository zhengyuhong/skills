// Package relay owns the public CLI contract and the account-scoped workflow.
package relay

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"codex-relay/internal/appserver"
	"codex-relay/internal/store"
)

type Object = map[string]any
type userError string

func (e userError) Error() string { return string(e) }

func Failure(err error) Object {
	var safe userError
	var rpc appserver.CallError
	if errors.As(err, &safe) || errors.As(err, &rpc) || errors.Is(err, store.ErrInvalid) || errors.Is(err, store.ErrConflict) {
		return Object{"error": err.Error()}
	}
	return Object{"error": "本机调用失败，请检查 Codex 登录、运行环境与原投递状态，勿重发"}
}

//go:embed commands.json
var registry []byte

type spec struct {
	Command     string   `json:"command"`
	Description string   `json:"description"`
	Options     []string `json:"options"`
	Stdin       bool     `json:"stdin"`
}

var caps struct {
	Commands []spec              `json:"commands"`
	RPC      map[string][]string `json:"rpc"`
}

func init() {
	if err := json.Unmarshal(registry, &caps); err != nil {
		panic(err)
	}
}

// Only a passive receipt lookup can outlive the normal command timeout.
const statusTimeout = 480

func capabilities() Object {
	return Object{"version": appserver.Version, "commands": caps.Commands, "rpc": caps.RPC, "timeout_seconds": 60, "status_timeout_seconds": statusTimeout}
}

type command struct {
	op, id, key, text, rpc string
	root, wait             int
	mid, mode, turn        string
	after                  int64
	projectsOnly           bool
	before, since          string
}

func parse(args []string, input io.Reader) (command, error) {
	c := command{wait: 60, after: -1}
	if len(args) == 1 && (args[0] == "capabilities" || args[0] == "--help") {
		c.op = "capabilities"
		return c, nil
	}
	if len(args) < 2 || len(args)%2 != 0 {
		return c, userError("请查 capabilities")
	}
	if args[0] == "rpc" {
		c.op, c.rpc = "rpc", args[1]
		allowed, ok := caps.RPC[c.rpc]
		if !ok || !(len(args) == 2 || len(args) == 4 && args[2] == "--json") {
			return c, userError("仅允许 capabilities 中的只读 RPC")
		}
		params := map[string]string{}
		if len(args) == 4 && (json.Unmarshal([]byte(args[3]), &params) != nil || params == nil) {
			return c, userError("查询参数不是合法 JSON")
		}
		for k, v := range params {
			if strings.HasSuffix(k, "?") || !slices.Contains(allowed, k) && !slices.Contains(allowed, k+"?") {
				return c, userError("不支持该查询参数")
			}
			if !store.Valid(v) {
				return c, userError("目标标识无效")
			}
			c.id = v
		}
		if slices.Contains(allowed, "threadId") && c.id == "" {
			return c, userError("目标标识无效")
		}
		return c, nil
	}
	i := slices.IndexFunc(caps.Commands, func(s spec) bool { return s.Command == args[0]+" "+args[1] })
	if i < 0 {
		return c, userError("请查 capabilities")
	}
	entry := caps.Commands[i]
	c.op = args[1]
	if c.op == "list" {
		c.op = args[0]
	}
	if c.op == "status" || c.op == "timeline" || c.op == "progress" || c.op == "events" || c.op == "reasoning" {
		c.wait = 0
	}
	seen := map[string]bool{}
	for i := 2; i < len(args); i += 2 {
		k, v := args[i], args[i+1]
		if seen[k] || strings.HasSuffix(k, "?") || !slices.Contains(entry.Options, k) && !slices.Contains(entry.Options, k+"?") {
			return c, userError("参数重复或无效")
		}
		seen[k] = true
		if k == "--view" {
			if v != "projects" {
				return c, userError("目录视图仅支持 projects")
			}
			c.projectsOnly = true
		} else if k == "--wait-seconds" {
			n, err := strconv.Atoi(v)
			minimum, maximum := 0, 60
			if c.op == "wait" {
				minimum = 1
			} else if c.op == "status" {
				maximum = statusTimeout
			}
			if err != nil || n < minimum || n > maximum || strconv.Itoa(n) != v {
				return c, userError("等待秒数须为 " + strconv.Itoa(minimum) + " 到 " + strconv.Itoa(maximum))
			}
			c.wait = n
		} else if k == "--after" {
			n, err := strconv.ParseInt(v, 10, 64)
			if err != nil || n < 0 || strconv.FormatInt(n, 10) != v {
				return c, userError("事件游标无效")
			}
			c.after = n
		} else if k == "--mode" {
			if v != "send" && v != "queue" && v != "steer" {
				return c, userError("投递模式无效")
			}
			c.mode = v
		} else if k == "--root" {
			n, err := strconv.Atoi(v)
			if err != nil || n < 1 || n > 999999 || strconv.Itoa(n) != v {
				return c, userError("根目录序号无效")
			}
			c.root = n
		} else if !store.Valid(v) {
			return c, userError("目标标识无效")
		} else if k == "--before" {
			c.before = v
		} else if k == "--since" {
			c.since = v
		} else if k == "--turn-id" {
			c.turn = v
		} else if k == "--message-id" {
			c.mid = v
		} else if k == "--thread-id" || k == "--project-id" {
			c.id = v
		} else {
			c.key = v
		}
	}
	for _, k := range entry.Options {
		if !strings.HasSuffix(k, "?") && !seen[k] {
			return c, userError("目标标识无效")
		}
	}
	if c.op == "status" && c.wait > 0 && c.mid == "" {
		return c, userError("等待回复需要指定原消息回执")
	}
	if c.op == "timeline" && c.wait > 0 && c.since == "" {
		return c, userError("等待新事件需要会话游标")
	}
	if c.before != "" && c.since != "" {
		return c, userError("一次只能选择一个翻页方向")
	}
	if c.op == "prepare" && (c.mode == "steer") != (c.turn != "") {
		return c, userError("补充指令必须绑定执行轮次")
	}
	if c.op == "steer" || c.op == "queue" {
		c.mode = c.op
		c.wait = 0
	}
	if c.mode == "" {
		c.mode = "send"
	}
	if entry.Stdin {
		b, err := io.ReadAll(io.LimitReader(input, 65537))
		if err != nil || len(b) > 65536 {
			return c, userError("正文过长")
		}
		if !utf8.Valid(b) {
			return c, userError("正文不是合法 UTF-8")
		}
		b = bytes.TrimPrefix(b, []byte("\xef\xbb\xbf"))
		if bytes.HasSuffix(b, []byte("\n")) {
			b = bytes.TrimSuffix(b[:len(b)-1], []byte("\r"))
		}
		c.text = string(b)
		if strings.TrimSpace(c.text) == "" || utf8.RuneCount(b) > 16000 {
			return c, userError("正文为空或超过 16000 字")
		}
	}
	return c, nil
}
