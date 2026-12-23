//go:build integration

package tests

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Check the methods and request fields against the installed Codex CLI.
// In particular, project and queue methods require the experimental schema.
func TestInstalledProtocol(t *testing.T) {
	dir := t.TempDir()
	cmd := exec.Command("codex", "app-server", "generate-json-schema", "--experimental", "--out", dir)
	cmd.Env = []string{"HOME=" + dir, "CODEX_HOME=" + dir, "PATH=" + os.Getenv("PATH"), "TMPDIR=" + dir}
	check(t, cmd.Run())
	raw, err := os.ReadFile(filepath.Join(dir, "ClientRequest.json"))
	check(t, err)
	var schema struct {
		Definitions map[string]struct {
			Properties map[string]json.RawMessage
			Required   []string
		}
		OneOf []struct {
			Properties struct {
				Method struct{ Enum []string }
				Params struct {
					Ref string `json:"$ref"`
				}
			}
		}
	}
	check(t, json.Unmarshal(raw, &schema))
	refs := map[string]string{}
	for _, method := range schema.OneOf {
		for _, name := range method.Properties.Method.Enum {
			refs[name] = strings.TrimPrefix(method.Properties.Params.Ref, "#/definitions/")
		}
	}
	expected := map[string]string{
		"initialize":         "clientInfo capabilities",
		"account/read":       "refreshToken",
		"project/list":       "limit cursor",
		"thread/list":        "archived currentAccountOnly useStateDbOnly sourceKinds includedThreadIds limit cursor",
		"thread/start":       "projectId cwd ephemeral",
		"thread/name/set":    "threadId name",
		"thread/read":        "threadId includeTurns",
		"thread/resume":      "threadId excludeTurns",
		"thread/queue/list":  "threadId limit cursor",
		"turn/steer":         "threadId expectedTurnId clientUserMessageId input",
		"thread/queue/start": "threadId queuedSubmissionId",
		"thread/queue/add":   "threadId clientUserMessageId input",
	}
	for method, fields := range expected {
		def, ok := schema.Definitions[refs[method]]
		if !ok {
			t.Errorf("missing method %s", method)
			continue
		}
		sent := strings.Fields(fields)
		for _, name := range sent {
			if def.Properties[name] == nil {
				t.Errorf("missing %s.%s", method, name)
			}
		}
		for _, name := range def.Required {
			if !slices.Contains(sent, name) {
				t.Errorf("missing required parameter %s.%s", method, name)
			}
		}
	}
}
