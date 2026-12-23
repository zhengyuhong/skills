package relay

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"codex-relay/internal/appserver"
	"codex-relay/internal/store"
)

// Keep socket paths short on macOS. Refuse links and any directory not
// private to our uid. Hash the account, both homes and full thread ID.
func (s *session) address(id string) (string, error) {
	uid := os.Getuid()
	dir := filepath.Join("/tmp", fmt.Sprintf("codex-relay-%d", uid))
	if err := os.Mkdir(dir, 0700); err != nil && !os.IsExist(err) {
		return "", err
	}
	st, err := os.Lstat(dir)
	if err != nil {
		return "", err
	}
	if !st.IsDir() || st.Mode().Perm() != 0700 || int(st.Sys().(*syscall.Stat_t).Uid) != uid {
		return "", userError("会话通信目录权限异常")
	}
	home := os.Getenv("HOME")
	code := os.Getenv("CODEX_HOME")
	if code == "" {
		code = filepath.Join(home, ".codex")
	}
	key := digest(js([]string{canonical(home), canonical(code), s.account, id}))
	return filepath.Join(dir, key[:40]+".sock"), nil
}

type request struct {
	Args []string
	Text string
}

// Serialize only socket creation. A failed exchange after connecting is
// ambiguous and must never fall through to a second local delivery.
func (s *session) route(c command, args []string, start bool) (net.Listener, Object, error) {
	path, err := s.address(c.id)
	if err != nil {
		return nil, nil, err
	}
	guard, err := os.Open(filepath.Dir(path))
	if err != nil {
		return nil, nil, err
	}
	defer guard.Close()
	if err = syscall.Flock(int(guard.Fd()), syscall.LOCK_EX); err != nil {
		return nil, nil, err
	}
	conn, err := net.DialTimeout("unix", path, time.Second)
	if err == nil {
		guard.Close()
		defer conn.Close()
		conn.SetDeadline(time.Now().Add(45 * time.Second))
		var result Object
		if json.NewEncoder(conn).Encode(request{args, c.text}) != nil || json.NewDecoder(conn).Decode(&result) != nil || result == nil {
			return nil, nil, userError("会话连接中断，请核对投递，勿重发")
		}
		return nil, result, nil
	}
	if !errors.Is(err, syscall.ENOENT) && !errors.Is(err, syscall.ECONNREFUSED) {
		return nil, nil, err
	}
	if !start {
		return nil, nil, nil
	}
	if errors.Is(err, syscall.ECONNREFUSED) {
		st, e := os.Lstat(path)
		if e != nil || st.Mode()&os.ModeSocket == 0 {
			return nil, nil, userError("会话通信路径异常")
		}
		if e = os.Remove(path); e != nil {
			return nil, nil, e
		}
	}
	l, err := net.Listen("unix", path)
	return l, nil, err
}
func routed(op string) bool {
	switch op {
	case "wait", "send", "steer", "queue", "approve", "cancel", "prepare", "revise", "question", "pending", "status", "bind", "draft":
		return true
	}
	return false
}

func (s *session) handle(id string, conn net.Conn) {
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(35 * time.Second))
	var r request
	if json.NewDecoder(io.LimitReader(conn, 512<<10)).Decode(&r) != nil {
		return
	}
	c, err := parse(r.Args, strings.NewReader(r.Text+"\n"))
	if err != nil || c.id != id || !routed(c.op) {
		return
	}
	out, err := s.operate(c)
	if err != nil {
		out = Failure(err)
	}
	json.NewEncoder(conn).Encode(out)
}

// The single owner services IPC and App Server events serially. A completed
// turn is not an exit signal: native queue consumption may still be pending.
func (s *session) serve(id string, l net.Listener) {
	incoming := make(chan net.Conn)
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		for {
			c, e := l.Accept()
			if e != nil {
				return
			}
			select {
			case incoming <- c:
			case <-stop:
				c.Close()
				return
			}
		}
	}()
	var stream progressStream
	var idle time.Time
	failures := 0
	next := time.Now()
	timer := time.NewTicker(100 * time.Millisecond)
	defer timer.Stop()
	for {
		select {
		case conn := <-incoming:
			s.handle(id, conn)
			idle = time.Time{}
			next = time.Now()
		default:
		}
		ev, err := s.client.Next(timer.C)
		if err != nil && !errors.Is(err, appserver.ErrTimeout) {
			return
		}
		if ev.ThreadID == id {
			if ev.Method == "thread/closed" {
				return
			}
			stream.observe(s.db, ev)
			// Do not fetch the entire thread for each streamed token.
			if ev.Method == "turn/started" || ev.Method == "turn/completed" {
				next = time.Now()
			}
		}
		stream.flushQuiet(s.db)
		if time.Now().Before(next) {
			continue
		}
		next = time.Now().Add(2 * time.Second)
		if _, e := os.Stat(os.Getenv("HOME")); os.IsNotExist(e) {
			return
		}
		t, err := s.read(id)
		if err != nil {
			failures++
			if failures >= 3 || errors.Is(err, io.ErrUnexpectedEOF) {
				return
			}
			continue
		}
		v, err := s.snapshot(t, store.State{})
		if err != nil {
			failures++
			if failures >= 3 {
				return
			}
			continue
		}
		failures = 0
		// A local SQLite issue must not shut down an active remote turn.
		// Subsequent reads reconcile the same native IDs.
		_ = s.db.Reconcile(id, v.seen)
		if t.Status.Type == "active" || v.active != "" && t.Status.Type != "idle" {
			idle = time.Time{}
			next = time.Now().Add(15 * time.Second)
			continue
		}
		if idle.IsZero() {
			idle = time.Now()
		} else if time.Since(idle) >= 3*time.Second && (len(v.pending) == 0 || time.Since(idle) >= 30*time.Second) {
			// Interrupted turns can leave a paused queue. Do not keep an idle
			// process alive forever or auto-start work after an interruption.
			return
		}
	}
}
