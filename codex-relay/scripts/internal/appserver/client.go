// Package appserver speaks the local Codex stdio protocol. One command owns
// its connection and issues requests serially, preserving early turn events.
package appserver

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"time"
)

const Version = "1.0.0"

// CallError contains only the local method name. Never forward server detail.
type CallError string

func (e CallError) Error() string { return string(e) + " 失败，请核实状态" }

var ErrTimeout = errors.New("Codex response timed out")
var ErrWriter = errors.New("thread already has an active writer")

// Keep an explicit projection of displayable progress. Tool inputs, output,
// raw reasoning and file diffs must not enter the progress log.
type Event struct {
	Method, ThreadID, TurnID string
	ItemID, Delta            string
	SummaryIndex             int
	Item                     struct {
		ID, Type, Phase, Text, Status string
		Summary                       []string
	}
	Plan []struct{ Step, Status string }
}

func observe(method string) bool {
	switch method {
	case "turn/started", "turn/completed", "thread/closed", "turn/plan/updated",
		"item/started", "item/completed", "item/reasoning/summaryTextDelta":
		return true
	}
	return false
}

type frame struct {
	ID     json.RawMessage
	Method string
	Params struct {
		Event
		Turn struct{ ID string }
	}
	Result json.RawMessage
	Error  *struct {
		Code    int
		Message string
	}
}

type Client struct {
	cmd      *exec.Cmd
	input    io.WriteCloser
	output   <-chan frame
	stop     chan struct{}
	seq      int
	early    []Event
	Deadline time.Time
}

func Open() (*Client, error) { return OpenContext(context.Background()) }

// The optional deadline applies only to this client, never to another writer.
func OpenContext(ctx context.Context) (*Client, error) {
	cmd := exec.CommandContext(ctx, "codex", "app-server", "--stdio")
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		in.Close()
		return nil, err
	}
	if err = cmd.Start(); err != nil {
		in.Close()
		out.Close()
		return nil, errors.New("无法启动 codex app-server，请检查 PATH")
	}
	ch := make(chan frame, 32)
	c := &Client{cmd: cmd, input: in, output: ch, stop: make(chan struct{})}
	go func() {
		defer close(ch)
		reader := bufio.NewReader(out)
		for {
			line, err := reader.ReadBytes('\n')
			if len(line) > 0 {
				var m frame
				if json.Unmarshal(line, &m) == nil {
					if len(m.ID) > 0 || observe(m.Method) {
						select {
						case ch <- m:
						case <-c.stop:
							return
						}
					}
				}
			}
			if err != nil {
				return
			}
		}
	}()
	init := map[string]any{"clientInfo": map[string]string{"name": "codex_relay", "title": "Codex Relay", "version": Version}, "capabilities": map[string]bool{"experimentalApi": true, "requestAttestation": false}}
	if err = c.Call("initialize", init, nil); err == nil {
		err = c.send(map[string]any{"method": "initialized"})
	}
	if err != nil {
		c.Close()
		return nil, err
	}
	return c, nil
}

func (c *Client) send(x any) error { return json.NewEncoder(c.input).Encode(x) }

func (c *Client) read(deadline <-chan time.Time) (frame, error) {
	for {
		select {
		case <-deadline:
			return frame{}, ErrTimeout
		case m, ok := <-c.output:
			if !ok {
				return frame{}, io.ErrUnexpectedEOF
			}
			if len(m.ID) > 0 && m.Method != "" {
				// A chat confirmation never grants system/tool permissions.
				err := c.send(map[string]any{"id": m.ID, "error": map[string]any{"code": -32601, "message": "Interactive requests are not supported"}})
				if err != nil {
					return frame{}, err
				}
				continue
			}
			return m, nil
		}
	}
}

func (m frame) event() Event {
	e := m.Params.Event
	e.Method = m.Method
	if e.TurnID == "" {
		e.TurnID = m.Params.Turn.ID
	}
	return e
}

func (c *Client) Call(method string, params map[string]any, result any) error {
	c.seq++
	if err := c.send(map[string]any{"id": c.seq, "method": method, "params": params}); err != nil {
		return err
	}
	wait := 30 * time.Second
	if !c.Deadline.IsZero() {
		wait = min(wait, time.Until(c.Deadline))
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	for {
		m, err := c.read(timer.C)
		if err != nil {
			return fmt.Errorf("%s: %w", method, err)
		}
		if m.Method != "" {
			c.early = append(c.early, m.event())
			continue
		}
		if string(m.ID) != fmt.Sprint(c.seq) {
			continue
		}
		if m.Error != nil {
			if method == "thread/resume" && strings.Contains(strings.ToLower(m.Error.Message), "active writer") {
				return ErrWriter
			}
			// Do not echo raw server errors, which may contain private data.
			return CallError(method)
		}
		if result == nil {
			return nil
		}
		if len(m.Result) == 0 || string(m.Result) == "null" {
			return fmt.Errorf("missing result for %s", method)
		}
		return json.Unmarshal(m.Result, result)
	}
}

func (c *Client) Next(deadline <-chan time.Time) (Event, error) {
	if len(c.early) > 0 {
		e := c.early[0]
		c.early = c.early[1:]
		return e, nil
	}
	for {
		m, err := c.read(deadline)
		if err != nil {
			return Event{}, err
		}
		if m.Method != "" {
			return m.event(), nil
		}
	}
}

func (c *Client) Close() {
	close(c.stop)
	c.input.Close()
	kill := time.AfterFunc(1500*time.Millisecond, func() { _ = c.cmd.Process.Kill() })
	_ = c.cmd.Wait()
	kill.Stop()
}
