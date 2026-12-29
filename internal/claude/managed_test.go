package claude

import (
	"slices"
	"strings"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/fake"
)

func TestManagedClaudeDeliversPromptsAndReportsNativeTurns(t *testing.T) {
	r := computer(t, false)
	cloud := fake.NewChat(t)
	cloud.EnableTurns()
	r.runner.Version = "test"
	r.write(".claude/version", "2.1.358 (Claude Code)")
	r.job.Address = cloud.Address("FIRSTKEY")
	r.host.base = cloud.URL
	r.start()
	wait := func(text string) {
		t.Helper()
		fake.Eventually(t, text, func() bool {
			return slices.ContainsFunc(cloud.Said(), func(s string) bool { return strings.Contains(s, text) })
		})
	}

	cloud.Say("First prompt")
	wait(`"state":"started","delivery":"delivery-1"`)
	if heard := r.file("heard"); !strings.Contains(heard, "First prompt") || strings.Contains(heard, first) {
		t.Fatal(heard)
	}
	started := r.starts()
	if len(started) != 1 || strings.Contains(started[0].Files["--mcp-config"], "FIRSTKEY") {
		t.Fatal("Claude received a CloudReady key instead of the SDK bridge")
	}

	// A thinking agent can use the CloudReady endpoint through the same SDK bridge.
	r.do(map[string]any{"request": map[string]any{"subtype": "mcp_message", "server_name": "cloudready",
		"message": map[string]any{"jsonrpc": "2.0", "id": 7, "method": "tools/call", "params": map[string]any{
			"name": "reply", "arguments": map[string]any{"text": "Thinking agent answer", "task": "task-1"},
		}}}})
	wait("Thinking agent answer")
	cloud.Say("Follow-up")
	r.sent <- struct{}{}
	wait(`"state":"steered","delivery":"delivery-2"`)
	r.says(map[string]any{"type": "result", "subtype": "success", "terminal_reason": "completed", "result": "Claude's answer"})
	wait("Claude's answer")
	wait(`"state":"completed"`)
	cloud.Say("New turn")
	wait(`"state":"started","delivery":"delivery-3"`)
	r.says(map[string]any{"type": "result", "subtype": "error_during_execution", "terminal_reason": "aborted_streaming", "is_error": true})
	wait(`"state":"interrupted"`)
	if strings.Contains(r.needed(), "+turn-failed") {
		t.Fatal(r.needed())
	}
}
