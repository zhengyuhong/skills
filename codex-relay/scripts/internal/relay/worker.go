package relay

import (
	"encoding/json"
	"io"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"syscall"
)

// The detached writer receives only the original validated command and stdin.
// Its stdout carries a single private receipt. Foreground polling has a separate
// App Server connection and can exit without closing the writer's pipes.
func deliver(args []string, c command) (Object, error) {
	self, err := os.Executable()
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(self, append([]string{"--internal-writer"}, args...)...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Stdin = strings.NewReader(c.text + "\n")
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	defer pipe.Close()
	if err = cmd.Start(); err != nil {
		return nil, err
	}
	var receipt Object
	err = json.NewDecoder(pipe).Decode(&receipt)
	go cmd.Wait()
	if err != nil {
		return nil, userError("投递未核实，请查进度，勿重发")
	}
	account, _ := receipt["account"].(string)
	delete(receipt, "account")
	if receipt["status"] != "waiting" && (receipt["status"] != "queued" || c.wait == 0 || receipt["mode"] == "queue") {
		return receipt, nil
	}
	c.mid, _ = receipt["message_id"].(string)
	if account == "" || c.mid == "" {
		return nil, userError("入队回执缺失，勿重发")
	}
	s, err := open(account)
	if err == nil {
		defer s.client.Close()
		defer s.db.Close()
		progress := "queued"
		if c.op == "wait" {
			progress, _ = receipt["progress"].(string)
		}
		out, e := s.follow(c, progress)
		if e == nil {
			return out, nil
		}
	}
	if c.op == "wait" {
		return nil, userError("查收失败，请查原回执，勿重发")
	}
	receipt["error"] = "已入队，查收失败，请查原会话，勿重发"
	return receipt, nil
}

func Run(args []string, input io.Reader) (Object, error) {
	worker := len(args) > 0 && args[0] == "--internal-writer"
	if worker {
		args = args[1:]
		signal.Ignore(syscall.SIGPIPE)
	}
	c, err := parse(args, input)
	if err != nil {
		return nil, err
	}
	write := c.op == "wait" || c.op == "queue" || c.op == "steer" || c.op == "send" || c.op == "approve" || c.op == "cancel"
	if worker && !write {
		return nil, userError("无效的投递")
	}
	if c.op == "capabilities" {
		return capabilities(), nil
	}
	if write && !worker {
		return deliver(args, c)
	}
	s, err := open("")
	if err != nil {
		return nil, err
	}
	defer s.client.Close()
	defer s.db.Close()
	// Passive waits must not occupy the writer socket or resume a paused queue.
	if c.op == "status" && c.wait > 0 {
		return s.follow(c, "unconfirmed")
	}
	var out Object
	var l net.Listener
	if routed(c.op) {
		l, out, err = s.route(c, args, worker)
		if l != nil {
			defer l.Close()
		}
	}
	if err == nil && out == nil {
		out, err = s.run(c)
	}
	if !worker {
		return out, err
	}
	if err != nil {
		out = Failure(err)
	}
	json.NewEncoder(os.Stdout).Encode(out)
	os.Stdout.Close()
	if l != nil && s.owned {
		s.serve(c.id, l)
	}
	return nil, nil
}
