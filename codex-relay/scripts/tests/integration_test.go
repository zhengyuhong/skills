//go:build integration

package tests

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"codex-relay/internal/appserver"
)

type object = map[string]any

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func require(t *testing.T, ok bool, what string) {
	t.Helper()
	if !ok {
		t.Fatal(what)
	}
}

func install(t *testing.T, home, client string) string {
	platform := runtime.GOOS + "-" + runtime.GOARCH
	pkg := "codex-relay-" + platform + ".zip"
	path := filepath.Join("../dist", pkg)
	z, err := zip.OpenReader(path)
	check(t, err)
	defer z.Close()
	require(t, len(z.File) == 2, "unexpected package entries")
	for i, name := range []string{"SKILL.md", "scripts/codex-relay"} {
		f := z.File[i]
		require(t, f.Name == name, "unexpected path")
		r, err := f.Open()
		check(t, err)
		data, err := io.ReadAll(r)
		check(t, err)
		check(t, r.Close())
		source := "../../SKILL.md"
		if i == 1 {
			source = filepath.Join("../bin", platform, name)
			require(t, f.Mode()&0111 != 0, "missing execute permission")
		}
		want, err := os.ReadFile(source)
		check(t, err)
		require(t, bytes.Equal(want, data), "stale zip entry")
	}
	// Run the real offline installer so each client uses its own installed files.
	dir := t.TempDir()
	data, err := os.ReadFile(path)
	check(t, err)
	check(t, os.WriteFile(filepath.Join(dir, pkg), data, 0600))
	manifest := fmt.Sprintf("%x  %s\n", sha256.Sum256(data), pkg)
	check(t, os.WriteFile(filepath.Join(dir, "SHA256SUMS"), []byte(manifest), 0600))
	args := []string{"../install.sh", "--from", dir}
	root := ".agents"
	if client == "workbuddy" {
		args = append(args, "--workbuddy")
		root = ".workbuddy"
	}
	cmd := exec.CommandContext(t.Context(), "sh", args...)
	cmd.Env = []string{"HOME=" + home, "PATH=" + os.Getenv("PATH")}
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("install %s: %v: %s", client, err, output)
	}
	return filepath.Join(home, root, "skills", "codex-relay", "scripts", "codex-relay")
}

// The actual CLI and database run in an isolated home. Only /responses is local.
func model(t *testing.T, calls *atomic.Int32, gates map[string]chan struct{}) string {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || !strings.HasSuffix(r.URL.Path, "/responses") {
			http.NotFound(w, r)
			return
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			return
		}
		n := calls.Add(1)
		if bytes.Contains(body, []byte("STREAM_PROGRESS")) {
			w.Header().Set("Content-Type", "text/event-stream")
			write := func(typ string, data object) {
				data["type"] = typ
				b, _ := json.Marshal(data)
				fmt.Fprintf(w, "event: %s\ndata: %s\n\n", typ, b)
				w.(http.Flusher).Flush()
			}
			gate := func(key string) bool {
				select {
				case <-gates[key]:
					return true
				case <-time.After(25 * time.Second):
					t.Errorf("progress gate %s timed out", key)
				case <-r.Context().Done():
				}
				return false
			}
			write("response.created", object{"response": object{"id": "resp_events", "status": "in_progress"}})
			if !gate("show_summary") {
				return
			}
			summary := object{"id": "rs_events", "type": "reasoning", "summary": []object{{"type": "summary_text", "text": "准备检查测试数据"}}}
			write("response.output_item.done", object{"output_index": 0, "item": summary})
			comment := object{"id": "msg_events", "type": "message", "role": "assistant", "phase": "commentary", "status": "completed", "content": []object{{"type": "output_text", "text": "检查进度 50%", "annotations": []string{}}}}
			write("response.output_item.done", object{"output_index": 1, "item": comment})
			if !gate("show_answer") {
				return
			}
			answer := object{"id": "msg_end", "type": "message", "role": "assistant", "phase": "final_answer", "status": "completed", "content": []object{{"type": "output_text", "text": "最终文本", "annotations": []string{}}}}
			write("response.output_item.done", object{"output_index": 2, "item": answer})
			write("response.completed", object{"response": object{"id": "resp_events", "status": "completed", "output": []object{summary, comment, answer}}})
			return
		}
		for marker, gate := range gates {
			if bytes.Contains(body, []byte(marker)) {
				select {
				case <-gate:
				case <-time.After(40 * time.Second):
					t.Errorf("model gate %s timed out", marker)
				case <-r.Context().Done():
					return
				}
			}
		}
		if n == 4 && bytes.Contains(body, []byte("DELAY_TEST")) {
			time.Sleep(66 * time.Second)
		}
		id := fmt.Sprint("resp_", n)
		item := object{"id": fmt.Sprint("msg_", n), "type": "message", "role": "assistant", "phase": "final_answer", "status": "completed", "content": []object{{"type": "output_text", "text": fmt.Sprintf("答复%d，是否继续？", n), "annotations": []string{}}}}
		w.Header().Set("Content-Type", "text/event-stream")
		for _, event := range []object{
			{"type": "response.created", "response": object{"id": id, "status": "in_progress"}},
			{"type": "response.output_item.done", "output_index": 0, "item": item},
			{"type": "response.completed", "response": object{"id": id, "status": "completed", "output": []object{item}}},
		} {
			data, _ := json.Marshal(event)
			fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event["type"], data)
		}
	}))
	t.Cleanup(server.Close)
	return server.URL
}

func TestPackagedRelay(t *testing.T) {
	for _, client := range []string{"doubao", "workbuddy"} {
		t.Run(client, func(t *testing.T) {
			testPackagedRelay(t, client)
		})
	}
}

func testPackagedRelay(t *testing.T, client string) {
	temp := t.TempDir()
	home := filepath.Join(temp, "home")
	executable := install(t, home, client)
	other := "workbuddy"
	if client == "workbuddy" {
		other = "doubao"
	}
	peer := install(t, home, other)
	code := filepath.Join(home, "codex")
	cwd := filepath.Join(temp, "workspace")
	check(t, os.MkdirAll(code, 0700))
	check(t, os.Mkdir(cwd, 0700))
	var calls atomic.Int32
	gates := map[string]chan struct{}{"show_summary": make(chan struct{}), "show_answer": make(chan struct{}), "PAUSE_A": make(chan struct{}), "PAUSE_B": make(chan struct{}), "EXTERNAL_TASK": make(chan struct{}), "PAUSE_CRASH": make(chan struct{})}
	config := fmt.Sprintf(`model="mock-model"
model_provider="local_test"
sandbox_mode="read-only"
[features]
plugins=false
[model_providers.local_test]
name="Local Test"
base_url="%s/v1"
wire_api="responses"
requires_openai_auth=false
request_max_retries=0
stream_max_retries=0
`, model(t, &calls, gates))
	check(t, os.WriteFile(filepath.Join(code, "config.toml"), []byte(config), 0600))
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", code)
	t.Setenv("TMPDIR", temp)
	t.Chdir(cwd)
	for _, key := range []string{"OPENAI_API_KEY", "CODEX_API_KEY", "OPENAI_BASE_URL"} {
		t.Setenv(key, "")
	}
	control, err := appserver.Open()
	check(t, err)
	defer control.Close()
	var project struct{ Project struct{ ID string } }
	check(t, control.Call("project/create", object{"name": "测试项目", "roots": []object{{"path": cwd}}, "idempotencyKey": "one"}, &project))
	pid := project.Project.ID
	invoke := func(body, op string, args ...string) (object, error) {
		cmd := exec.CommandContext(t.Context(), executable, append(strings.Fields(op), args...)...)
		cmd.Env = []string{"HOME=" + home, "CODEX_HOME=" + code, "PATH=" + os.Getenv("PATH"), "LANG=en_US.UTF-8", "TMPDIR=" + temp}
		cmd.Stdin = strings.NewReader(body)
		data, err := cmd.Output()
		var result object
		if e := json.Unmarshal(data, &result); e != nil {
			return nil, e
		}
		if (err == nil) != (result["error"] == nil) {
			return nil, fmt.Errorf("exit code mismatch: %s", op)
		}
		return result, err
	}
	ok := func(body, op string, args ...string) object {
		t.Helper()
		r, e := invoke(body, op, args...)
		if e != nil {
			t.Fatalf("%s failed: %v %v", op, e, r["error"])
		}
		return r
	}
	reject := func(body, op string, args ...string) {
		t.Helper()
		r, e := invoke(body, op, args...)
		if e == nil || r["error"] == nil {
			t.Fatalf("expected controlled rejection of %s", op)
		}
	}
	create := func(title string) string { return ok(title, "thread create", "--project-id", pid)["id"].(string) }
	// Exercise the two input forms used by the WorkBuddy terminal, without
	// interpolating the user's text into a shell script.
	shell := func(script string, args ...string) object {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "sh", append([]string{"-c", script, "sh", executable}, args...)...)
		data, err := cmd.Output()
		check(t, err)
		var result object
		check(t, json.Unmarshal(data, &result))
		return result
	}
	title := "新会话 $(echo ignored) \"hello\""
	var id string
	if client == "workbuddy" {
		created := shell(`printf '%s\n' "$2" | "$1" thread create --project-id "$3"`, title, pid)
		require(t, created["name"] == title, "title changed")
		id = created["id"].(string)
	} else {
		id = create(title)
	}
	args := func(extra ...string) []string { return append([]string{"--thread-id", id}, extra...) }
	act := func(body, op string, extra ...string) object { t.Helper(); return ok(body, op, args(extra...)...) }
	t.Run("directory_and_whitelist", func(t *testing.T) {
		caps := ok("", "capabilities")
		require(t, caps["version"] == "1.0.0", "Codex Relay version must stay at 1.0.0")
		require(t, len(caps["commands"].([]any)) == 25, "commands")
		require(t, ok("", "project list")["projects"].([]any)[0].(object)["id"] == pid, "project")
		check(t, control.Call("project/create", object{"name": "另一项目", "roots": []object{{"path": t.TempDir()}}, "idempotencyKey": "two"}, &project))
		directory := ok("", "thread list")["projects"].([]any)
		require(t, len(directory) == 2, "expected two test projects")
		view := ok("", "thread list", "--view", "projects")
		rows := view["projects"].([]any)
		require(t, len(rows) == len(directory) && view["sessions"] == nil, "project view leaked sessions or omitted projects")
		for i, item := range rows {
			r := item.(object)
			require(t, r["number"] == float64(i+1) && r["id"] == directory[i].(object)["id"], "project numbering changed")
			want := 0
			if r["id"] == pid {
				want = 1
			}
			require(t, r["session_count"] == float64(want) && r["roots"] == nil, "wrong project view")
		}
		reject("", "thread list", "--view", "unknown")
		for _, op := range []string{"project list", "rpc project/list"} {
			projects := ok("", op)["projects"].([]any)
			require(t, len(projects) == len(directory), op+" project count mismatch")
			for i, p := range projects {
				require(t, p.(object)["id"] == directory[i].(object)["id"], op+" project order mismatch")
			}
		}
		reject("", "rpc thread/archive")
		reject("", "rpc thread/list", "--json", `{"currentAccountOnly":false}`)
		reject("", "thread enter", "--thread-id", "../invalid")
		reject("bad", "message send", args("--thread-id", id)...)
		reject(" ", "thread create", "--project-id", pid)
		sessions := ok("", "thread list")["sessions"].([]any)
		require(t, slices.ContainsFunc(sessions, func(x any) bool { r := x.(object); return r["id"] == id && r["name"] == title }), "empty session missing")
		require(t, act("", "thread enter")["projectId"] == pid, "wrong project")
		payload := fmt.Sprintf(`{"threadId":%q}`, id)
		require(t, ok("", "rpc thread/read", "--json", payload)["thread"].(object)["name"] == title, "wrong thread")
		ok("", "rpc thread/queue/list", "--json", payload)
	})
	text := "测试 '引号' $(touch side_effect) 100% \\n\n第二行"
	var first object
	if client == "workbuddy" {
		file := filepath.Join(temp, "input text.txt")
		check(t, os.WriteFile(file, []byte(text), 0600))
		first = shell(`"$1" message send --thread-id "$2" < "$3"`, id, file)
	} else {
		first = act(text, "message send")
	}
	ref := first["current_ref"].(string)
	t.Run("receipts_and_ack", func(t *testing.T) {
		require(t, first["delivery"].(object)["text"] == "答复1，是否继续？", "wrong response")
		require(t, act(text, "message send")["status"] == "duplicate", "repeated send")
		require(t, act("", "message wait")["delivery"].(object)["ref"] == ref, "wrong receipt")
		require(t, act("", "message replay", "--ref", ref)["reply"].(object)["ref"] == ref, "replay")
		batch := act("", "message unread")
		require(t, len(batch["replies"].([]any)) == 1, "unread count")
		reject("", "message ack", args("--ack-token", first["ack_token"].(string))...)
		token := batch["ack_token"].(string)
		require(t, act("", "message ack", "--ack-token", token)["status"] == "heard", "ack")
		reject("", "message ack", args("--ack-token", token)...)
		require(t, len(act("", "message unread")["replies"].([]any)) == 0, "unread cursor")
		if _, err := os.Stat("side_effect"); !os.IsNotExist(err) {
			t.Fatal("shell injection")
		}
	})
	t.Run("shared_receipt_and_read_position", func(t *testing.T) {
		query := func(op string, extra ...string) object {
			t.Helper()
			cmd := exec.CommandContext(t.Context(), peer, append([]string{"message", op}, args(extra...)...)...)
			data, err := cmd.Output()
			check(t, err)
			var result object
			check(t, json.Unmarshal(data, &result))
			return result
		}
		status := query("status", "--message-id", first["message_id"].(string))
		require(t, status["delivery"].(object)["ref"] == ref, "receipt missing in "+other)
		require(t, len(query("unread")["replies"].([]any)) == 0, "read position lost in "+other)
		require(t, calls.Load() == 1, "checking the receipt caused another delivery")
	})
	t.Run("confirmation_race", func(t *testing.T) {
		q := act("原指令", "decision prepare")["token"].(string)
		updated := act("新指令", "decision revise", "--token", q)["token"].(string)
		poll := act("", "message status", "--message-id", first["message_id"].(string), "--wait-seconds", "1")
		require(t, poll["status"] == "decision" && poll["token"] == updated && poll["continue_wait"] != true, "approval must stop automatic waits")
		reject("", "decision approve", args("--token", q)...)
		require(t, act("", "decision question")["token"] == updated, "question")
		require(t, act("", "decision cancel", "--token", updated)["status"] == "cancelled" && calls.Load() == 1, "cancel")
		draft := act("草稿", "decision draft", "--ref", ref)
		act("", "decision cancel", "--token", draft["token"].(string))
		token := act("", "decision bind", "--ref", ref)["token"].(string)
		done := make(chan bool, 2)
		for range 2 {
			go func() { _, e := invoke("", "decision approve", args("--token", token)...); done <- e == nil }()
		}
		require(t, (<-done) != (<-done) && calls.Load() == 2, "approval must execute once")
		reject("", "decision approve", args("--token", token)...)
		reject("草稿", "decision draft", args("--ref", ref)...)
	})
	t.Run("existing_writer", func(t *testing.T) {
		other := create("已有写连接")
		check(t, control.Call("thread/resume", object{"threadId": other, "excludeTurns": true}, nil))
		r := ok("已有连接测试", "message send", "--thread-id", other)
		require(t, r["progress"] == "completed" && calls.Load() == 3, "writer conflict")
	})
	t.Run("legacy_database", func(t *testing.T) {
		before := act("", "message status")["delivery"].(object)["ref"]
		share := filepath.Join(home, ".local", "share")
		base := filepath.Join(share, "codex-relay")
		dirs, e := os.ReadDir(base)
		check(t, e)
		require(t, len(dirs) == 1, "account mismatch")
		account := dirs[0].Name()
		legacy := filepath.Join(share, "codex-remote", account)
		check(t, os.MkdirAll(legacy, 0700))
		db := filepath.Join(base, account, "relay.sqlite")
		check(t, os.Rename(db, filepath.Join(legacy, "remote.sqlite")))
		require(t, act("", "message status")["delivery"].(object)["ref"] == before, "lost receipt")
		if _, err := os.Stat(db); !os.IsNotExist(err) {
			t.Fatal("duplicate database")
		}
	})
	if os.Getenv("RELAY_LONG_TEST") == "1" {
		t.Run("timeout_then_wait", func(t *testing.T) {
			r := act("DELAY_TEST", "message send", "--wait-seconds", "3")
			require(t, r["status"] == "timeout" && r["continue_wait"] == true, "foreground should time out")
			supplement := act("超时后追加", "message steer", "--turn-id", r["active_turn_id"].(string))
			queued := act("超时后排队", "message queue")
			first := act("", "message status", "--message-id", r["message_id"].(string), "--wait-seconds", "480")
			require(t, first["elapsed_since_send_ms"].(float64) >= 60000, "elapsed time must include previous wait")
			require(t, first["progress"] == "completed" && first["turn_id"] == supplement["turn_id"], "lost original task")
			require(t, act("", "message wait", "--message-id", queued["message_id"].(string))["progress"] == "completed" && calls.Load() == 6, "lost worker or duplicated request")
		})
	}

	t.Run("steer_queue_and_wait", func(t *testing.T) {
		before := calls.Load()
		id = create("混合会话")
		first := act("PAUSE_A", "message send", "--wait-seconds", "1")
		require(t, first["status"] == "timeout" && first["continue_wait"] == true, fmt.Sprint(first))
		mid := first["message_id"].(string)
		for i := 0; i < 2; i++ {
			poll := act("", "message status", "--message-id", mid, "--wait-seconds", "1")
			require(t, poll["message_id"] == mid && poll["status"] == "timeout" && poll["continue_wait"] == true, fmt.Sprint(poll))
		}
		current := act("", "message pending")
		turn := current["active_turn_id"].(string)
		require(t, current["active_message_id"] == mid, "wrong turn")
		wait := make(chan object, 1)
		go func() {
			r, _ := invoke("", "message status", args("--message-id", mid, "--wait-seconds", "60")...)
			wait <- r
		}()
		steer := func(text string) object { return act(text, "message steer", "--turn-id", turn) }
		reject("late", "message steer", args("--turn-id", "wrong")...)
		a := steer("补充一")
		require(t, a["parent_message_id"] == mid && a["status"] == "accepted", "first steer")
		require(t, steer("补充一")["status"] == "duplicate", "steer duplicate")
		b := steer("补充二")
		q := act("补充三", "decision prepare", "--mode", "steer", "--turn-id", turn)
		c := act("", "decision approve", "--token", q["token"].(string))
		require(t, c["status"] == "accepted", "approved steer")
		reject("", "decision approve", args("--token", q["token"].(string))...)
		queue := []object{act("PAUSE_B", "message queue")}
		require(t, act("PAUSE_B", "message queue")["status"] == "duplicate", "repeated queue")
		queue = append(queue, act("普通发送", "message send", "--wait-seconds", "0"))
		poll := act("", "message status", "--message-id", queue[1]["message_id"].(string), "--wait-seconds", "1")
		require(t, poll["progress"] == "queued" && poll["continue_wait"] == true && poll["message_id"] == queue[1]["message_id"], fmt.Sprint(poll))
		for _, text := range []string{"独立三", "独立四"} {
			queue = append(queue, act(text, "message queue"))
		}
		draft := act("独立五", "decision prepare", "--mode", "queue")
		queue = append(queue, act("", "decision approve", "--token", draft["token"].(string)))
		pending := act("", "message pending")["queued"].([]any)
		require(t, len(pending) == 5, "wrong queue length")
		for i, q := range queue {
			require(t, pending[i].(object)["message_id"] == q["message_id"] && pending[i].(object)["queue_id"] == q["queue_id"], "native order")
		}
		require(t, act("", "message events", "--message-id", a["message_id"].(string))["turn_id"] == turn, "steer must share progress")
		queuedProgress := act("", "message progress", "--message-id", queue[0]["message_id"].(string))
		require(t, queuedProgress["progress"] == "queued" && len(queuedProgress["events"].([]any)) == 0, "queue inherited active progress")
		watch := make(chan object, 1)
		go func() {
			r, _ := invoke("", "message events", args("--message-id", queue[0]["message_id"].(string), "--after", "0", "--wait-seconds", "8")...)
			watch <- r
		}()
		close(gates["PAUSE_A"])
		next := <-watch
		require(t, next["status"] == "updated" && next["turn_id"] != turn, "queue monitor followed the wrong turn")
		select {
		case r := <-wait:
			require(t, r["progress"] == "completed" && r["turn_id"] == turn && r["message_id"] == mid && r["continue_wait"] != true, "waiter lost its original receipt")
			require(t, r["elapsed_since_send_ms"].(float64) > 3000, "missing previous waits")
		case <-time.After(12 * time.Second):
			t.Fatal("wait did not finish")
		}
		require(t, act("", "message pending")["active_turn_id"] != turn, "second task not started")
		reject("stale", "message steer", args("--turn-id", turn)...)
		for _, extra := range []object{a, b, c} {
			r := act("", "message status", "--message-id", extra["message_id"].(string))
			require(t, r["delivery"].(object)["ref"] == turn && r["parent_message_id"] == mid, "wrong steer result")
		}
		close(gates["PAUSE_B"])
		last := act("", "message wait", "--message-id", queue[4]["message_id"].(string), "--wait-seconds", "5")
		require(t, last["progress"] == "completed", "queue not drained")
		require(t, act("", "message pending")["count"] == float64(0), "pending")
		history := ok("", "rpc thread/read", "--json", fmt.Sprintf(`{"threadId":%q}`, id))["thread"].(object)["turns"].([]any)
		require(t, len(history) == 6 && calls.Load() == before+7, "expected one steered turn and five independent turns")
		for i, raw := range history {
			var got []string
			for _, item := range raw.(object)["items"].([]any) {
				x := item.(object)
				if x["type"] == "userMessage" {
					got = append(got, x["clientId"].(string))
				}
			}
			if i == 0 {
				require(t, slices.Equal(got, []string{mid, a["message_id"].(string), b["message_id"].(string), c["message_id"].(string)}), "steer order")
			} else {
				require(t, len(got) == 1 && got[0] == queue[i-1]["message_id"], "wrong queue order")
			}
		}
		batch := act("", "message unread")
		require(t, len(batch["replies"].([]any)) == 5 && batch["more"] == true, "unread duplicates")
		act("", "message ack", "--ack-token", batch["ack_token"].(string))
		require(t, len(act("", "message unread")["replies"].([]any)) == 1, "unread tail")
	})
	t.Run("external_active_writer", func(t *testing.T) {
		id = create("外部执行")
		check(t, control.Call("thread/resume", object{"threadId": id, "excludeTurns": true}, nil))
		var started struct{ Turn struct{ ID string } }
		check(t, control.Call("turn/start", object{"threadId": id, "input": []object{{"type": "text", "text": "EXTERNAL_TASK", "text_elements": []string{}}}}, &started))
		reject("补充", "message steer", args("--turn-id", started.Turn.ID)...)
		q := act("排队", "message queue")
		require(t, q["status"] == "queued", "external queue")
		close(gates["EXTERNAL_TASK"])
		r := act("", "message wait", "--message-id", q["message_id"].(string))
		require(t, r["progress"] == "completed" && r["turn_id"] != started.Turn.ID, "foreign task was steered")
	})

	t.Run("recover_without_redelivery", func(t *testing.T) {
		id = create("断连恢复")
		cmd := exec.CommandContext(t.Context(), executable, "--internal-writer", "message", "send", "--thread-id", id)
		cmd.Stdin = strings.NewReader("PAUSE_CRASH")
		pipe, e := cmd.StdoutPipe()
		check(t, e)
		check(t, cmd.Start())
		defer func() {
			if cmd.ProcessState == nil {
				cmd.Process.Kill()
				cmd.Wait()
			}
		}()
		var first object
		check(t, json.NewDecoder(pipe).Decode(&first))
		require(t, first["status"] == "queued", "first receipt")
		for i := 0; i < 30; i++ {
			if act("", "message pending")["active_turn_id"] != nil {
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
		q := act("崩溃后独立任务", "message queue")
		require(t, q["position"] == float64(1), "task not queued")
		check(t, cmd.Process.Kill())
		_ = cmd.Wait()
		close(gates["PAUSE_CRASH"])
		time.Sleep(time.Second)
		passive := act("", "message status", "--message-id", q["message_id"].(string), "--wait-seconds", "1")
		require(t, passive["status"] == "paused" && passive["continue_wait"] != true, fmt.Sprint(passive))
		res := act("", "message wait", "--message-id", q["message_id"].(string), "--wait-seconds", "12")
		if res["progress"] != "completed" {
			t.Fatalf("disconnect: %v pending=%v calls=%v", res, act("", "message pending"), calls.Load())
		}
		history := ok("", "rpc thread/read", "--json", fmt.Sprintf(`{"threadId":%q}`, id))["thread"].(object)["turns"].([]any)
		require(t, len(history) == 2, "unexpected additional turn on recovery")
		for i, mid := range []any{first["message_id"], q["message_id"]} {
			items := history[i].(object)["items"].([]any)
			require(t, items[0].(object)["clientId"] == mid, "lost or duplicated CID")
		}
	})

	t.Run("live_progress", func(t *testing.T) {
		id = create("实时事件")
		initial := act("", "thread enter")["timeline"].(object)
		require(t, initial["status"] == "empty" && len(initial["events"].([]any)) == 0, fmt.Sprint(initial))
		first := act("STREAM_PROGRESS", "message send", "--wait-seconds", "1")
		mid := first["message_id"].(string)
		p := act("", "message progress", "--message-id", mid)
		require(t, p["status"] == "updated" && p["events"].([]any)[0].(object)["kind"] == "started", fmt.Sprint(p))
		cursor := fmt.Sprint(p["cursor"])
		none := act("", "message reasoning", "--message-id", mid, "--wait-seconds", "1")
		require(t, none["status"] == "timeout" && len(none["events"].([]any)) == 0, "invented summary")
		ch := make(chan object, 1)
		go func() {
			r, _ := invoke("", "message events", args("--message-id", mid, "--after", cursor, "--wait-seconds", "8")...)
			ch <- r
		}()
		time.Sleep(350 * time.Millisecond)
		require(t, act("", "message pending")["active_turn_id"] == p["turn_id"], "blocked writer")
		close(gates["show_summary"])
		result := <-ch
		require(t, result["status"] == "updated" && result["turn_id"] == p["turn_id"], fmt.Sprint("wait: ", result))
		reason := act("", "message reasoning", "--message-id", mid)
		require(t, reason["status"] == "updated" && reason["events"].([]any)[0].(object)["text"] == "准备检查测试数据", fmt.Sprint("summary: ", reason))
		all := act("", "message events", "--after", cursor)
		items := all["events"].([]any)
		require(t, len(items) == 2 && items[1].(object)["text"] == "检查进度 50%", fmt.Sprint("events: ", all))
		require(t, act("", "message events", "--after", fmt.Sprint(all["cursor"]))["status"] == "no_update", "replayed a consumed event")
		require(t, len(act("", "message unread")["replies"].([]any)) == 0, "progress counted as final")
		active := act("", "thread timeline", "--since", initial["cursor"].(string))
		require(t, len(active["events"].([]any)) == 3 && active["events"].([]any)[0].(object)["text"] == "STREAM_PROGRESS", fmt.Sprint(active))
		require(t, active["status"] == "inProgress", fmt.Sprint(active))
		go func() {
			time.Sleep(350 * time.Millisecond)
			close(gates["show_answer"])
		}()
		tail := act("", "thread timeline", "--since", active["cursor"].(string), "--wait-seconds", "8")
		require(t, len(tail["events"].([]any)) == 1, fmt.Sprint(tail))
		done := act("", "message events", "--message-id", mid, "--after", fmt.Sprint(all["cursor"]), "--wait-seconds", "8")
		require(t, done["status"] == "finished" && done["progress"] == "completed", fmt.Sprint("terminal: ", done))

		replay := act("", "thread enter")["timeline"].(object)
		history := replay["events"].([]any)
		require(t, len(history) == 4 && len(active["events"].([]any))+len(tail["events"].([]any)) == 4, fmt.Sprint(active, tail, replay))
		for i, want := range []string{"STREAM_PROGRESS", "准备检查测试数据", "检查进度 50%", "最终文本"} {
			require(t, history[i].(object)["text"] == want, fmt.Sprint(replay))
		}
		latest := act("", "thread timeline", "--since", replay["cursor"].(string))
		require(t, len(latest["events"].([]any)) == 0 && latest["status"] == "completed", fmt.Sprint(latest))
		unread := act("", "message unread")
		require(t, len(unread["replies"].([]any)) == 1 && unread["replies"].([]any)[0].(object)["text"] == "最终文本", "missing final")
		act("", "message progress", "--message-id", mid)
		act("", "message ack", "--ack-token", unread["ack_token"].(string))
		reject("", "message progress", args("--message-id", "another")...)
	})
}
