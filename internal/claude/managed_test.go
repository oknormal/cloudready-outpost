package claude

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/fake"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

// managed is an agent whose chat Outpost holds. wait waits until CloudReady heard that.
func managed(t *testing.T, change ...func(*try)) (r *try, cloud *fake.Chat, wait func(text string)) {
	r, cloud = computer(t, false), fake.NewChat(t)
	cloud.EnableTurns()
	r.runner.Version = "test"
	r.write(".claude/version", "2.1.358 (Claude Code)")
	r.job.Address = cloud.Address("FIRSTKEY")
	r.host.base = cloud.URL
	for _, one := range change {
		one(r)
	}
	r.start()
	return r, cloud, func(text string) {
		t.Helper()
		fake.EventuallyWithin(t, 20*time.Second, text, func() bool {
			return slices.ContainsFunc(cloud.Said(), func(s string) bool { return strings.Contains(s, text) })
		})
	}
}

func TestManagedClaudeDeliversPromptsAndReportsNativeTurns(t *testing.T) {
	r, cloud, wait := managed(t)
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

func TestManagedClaudeAfterAFailedTurn(t *testing.T) {
	r, cloud, wait := managed(t)
	cloud.Say("First prompt")
	wait(`"state":"started","delivery":"delivery-1"`)
	r.ended(map[string]any{"is_error": true, "result": "API Error: 500"})
	wait(`"state":"failed"`)
	r.wantNeeds("+turn-failed")
	cloud.Say("Again, please")
	wait(`"state":"started","delivery":"delivery-2"`)
	if r.needed() != "+turn-failed" {
		t.Error("that it began says nothing about the message:", r.needed())
	}
	r.ended(map[string]any{"result": "All done"})
	wait("All done")
	r.wantNeeds("+turn-failed -turn-failed")
}

// An event of Monitor begins a turn, and nothing that Outpost sent did.
func TestManagedClaudeBeginsATurnByItself(t *testing.T) {
	r, cloud, wait := managed(t)
	said := func(text string) (times int) {
		for _, s := range cloud.Said() {
			times += strings.Count(s, text)
		}
		return times
	}
	completed := func(turns int) {
		t.Helper()
		r.eventually(fmt.Sprint("turns that are over: ", turns), func() bool { return said(`"state":"completed"`) == turns })
	}
	cloud.Say("Watch the deploy, and tell me when it fails")
	wait(`"state":"started","delivery":"delivery-1"`)
	r.ended(map[string]any{"result": "I watch it"})
	completed(1)

	r.saysText(nil)
	r.ended(map[string]any{"result": "The deploy failed"})
	wait("The deploy failed")
	completed(2)

	r.uses("mcp__cloudready__reply", "Sent") // it says it by itself
	r.ended(map[string]any{"result": "I told them"})
	completed(3)
	if said("I told them") > 0 {
		t.Error("it was said twice")
	}

	r.callsIn("a1", "b1", "Bash")
	r.front("b1")
	cloud.Say("That is the wrong branch")
	wait(`"state":"steered","delivery":"delivery-2"`)
	r.wantMoved("b1") // or the message waits until the command is over
	r.ended(map[string]any{"result": "I use the other one"})
	wait("I use the other one")
	completed(4)
	if got := said(`"state":"started"`); got != 4 {
		t.Errorf("%d turns began", got)
	}
}

// An agent lives for as long as its chat, so a crash days ago says nothing about this one.
func TestManagedClaudeCrashesNowAndThen(t *testing.T) {
	r, cloud, wait := managed(t, func(r *try) { r.runner.Steady = time.Millisecond })
	lives := func(n int) {
		t.Helper()
		r.eventually(fmt.Sprint("life ", n), func() bool {
			return len(r.starts()) == n && strings.Count(r.file("heard"), "You were started again") == n-1
		})
	}
	for n := 1; n < 4; n++ {
		cloud.Say(fmt.Sprint("Do ", n))
		wait(fmt.Sprintf(`"state":"started","delivery":"delivery-%d"`, n))
		r.ended(map[string]any{"result": fmt.Sprint("Done ", n)})
		wait(fmt.Sprint("Done ", n))
		r.begin(map[string]any{"exit": 3})
		lives(n + 1)
		r.ended(map[string]any{"result": "Nothing to continue"})
		r.reads(false)
	}
	r.begin(map[string]any{"exit": 3}) // the person asked for nothing since
	if err := r.ends(); reason(t, err) != protocol.Crashed {
		t.Error(err)
	}
	if len(r.starts()) != 4 {
		t.Error(len(r.starts()))
	}
}

// Claude Code says its session only after the first message, which can be days after Outpost started it again.
func TestManagedClaudeCrashesBeforeAMessage(t *testing.T) {
	r, cloud, wait := managed(t, func(r *try) { r.runner.Steady, r.job.Resume = time.Millisecond, "session-7" })
	r.begin(map[string]any{"exit": 3})
	r.eventually("it is started once more", func() bool { return len(r.starts()) == 2 })
	if s := r.starts()[1]; !strings.Contains(strings.Join(s.Args, " "), "--resume session-7") {
		t.Errorf("%+v", s.Args)
	}
	cloud.Say("Go on")
	wait(`"state":"started"`)
	if said := r.file("heard"); !strings.Contains(said, "Outpost started you again") || !strings.Contains(said, "Go on") {
		t.Error(said)
	}
	r.ended(map[string]any{"result": "I know what we did"})
	wait("I know what we did")
}

// Programs in JavaScript cut a text between the two halves of an emoji, and write the half that is left.
func TestManagedClaudeWithHalfAnEmoji(t *testing.T) {
	r, cloud, wait := managed(t)
	raw := func(line string) string { return r.do(map[string]any{"raw": []byte(line)}) }
	cloud.Say("First prompt")
	wait(`"state":"started","delivery":"delivery-1"`)
	if got := raw(`{"type":"control_request","request_id":"STEP","request":{"subtype":"can_use_tool","tool_name":"Bash","tool_use_id":"b1","input":{"command":"echo \ud83d"}}}`); !strings.Contains(got, "echo \ufffd") {
		t.Error(got)
	}
	raw(`{"type":"control_request","request_id":"STEP","request":{"subtype":"mcp_message","server_name":"cloudready","message":{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"reply","arguments":{"text":"It works \ud83d"}}}}}`)
	wait("It works \ufffd")
	raw(`{"type":"result","subtype":"success","terminal_reason":"completed","result":"All done \ud83d"}`)
	wait("All done \ufffd")
	wait(`"state":"completed"`)
}

func TestManagedClaudeBeginsOnceCloudReadyIsThere(t *testing.T) {
	r := computer(t, false)
	cloud := fake.NewChat(t)
	cloud.EnableTurns()
	cloud.Down(true)
	time.AfterFunc(2*time.Second, func() { cloud.Down(false) })
	r.runner.Version = "test"
	r.write(".claude/version", "2.1.358 (Claude Code)")
	r.job.Address = cloud.Address("FIRSTKEY")
	r.host.base = cloud.URL
	r.start()
	cloud.Say("First prompt")
	fake.Eventually(t, "it hears that", func() bool { return strings.Contains(r.file("heard"), "First prompt") })
}

func TestManagedClaudeReportsMeasuredScheduledUsage(t *testing.T) {
	for _, test := range []struct {
		name          string
		child, helper bool
	}{
		{name: "complete child coverage", child: true},
		{name: "missing child coverage"},
		{name: "usage outside the managed runtime", child: true, helper: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			r := computer(t, false)
			cloud := fake.NewChat(t)
			cloud.EnableUsage()
			r.runner.Version = "test"
			r.write(".claude/version", "2.1.358 (Claude Code)")
			r.job.Address = cloud.Address("FIRSTKEY")
			r.host.base = cloud.URL
			if test.helper {
				r.helpers = []settings.Kind{{ID: "quill", Name: "Quill"}}
				r.help = func(context.Context, string, string, string) (string, error) { return "Reviewed", nil }
			}
			r.start()
			cloud.Say("Check the result")
			wait := func(what string, matches func(string) bool) {
				t.Helper()
				fake.Eventually(t, what, func() bool { return slices.ContainsFunc(cloud.Said(), matches) })
			}
			wait("the scheduled delivery starts", func(line string) bool {
				return strings.HasPrefix(line, "report_turn ") && strings.Contains(line, `"state":"started"`)
			})
			r.do(map[string]any{"request": map[string]any{"subtype": "mcp_message", "server_name": "cloudready",
				"message": map[string]any{"jsonrpc": "2.0", "id": 7, "method": "tools/call", "params": map[string]any{
					"name": "report_usage", "arguments": map[string]any{"session": "forged"},
				}}}})
			assistant := func(id, parent string, usage map[string]int, content ...map[string]any) {
				r.says(map[string]any{"type": "assistant", "session_id": "native-session", "parent_tool_use_id": parent,
					"message": map[string]any{"id": id, "usage": usage, "content": content}})
			}
			root := map[string]int{"input_tokens": 400, "cache_creation_input_tokens": 250, "cache_read_input_tokens": 600, "output_tokens": 100}
			assistant("root", "", root, map[string]any{"type": "tool_use", "name": "Agent", "id": "agent-call"})
			if test.child {
				usage := map[string]int{"input_tokens": 0, "cache_read_input_tokens": 600, "output_tokens": 84}
				assistant("child", "agent-call", usage)
				assistant("child", "agent-call", usage)
			}
			r.says(map[string]any{"type": "user", "message": map[string]any{
				"content": []any{map[string]any{"type": "tool_result", "tool_use_id": "agent-call"}},
			}})
			root["output_tokens"] = 250
			assistant("root", "", root)
			root["output_tokens"] = 100
			assistant("root", "", root)
			if test.helper {
				said, ok := r.tool("ask_agent", map[string]any{"agent": "quill", "prompt": "Review this check"})
				if !ok || !strings.Contains(said, "Reviewed") {
					t.Fatal(said)
				}
			}
			r.says(map[string]any{"type": "result", "subtype": "error_during_execution", "is_error": true,
				"usage": map[string]int{"input_tokens": 9999, "output_tokens": 9999}})
			want := `"final":true,"complete":false`
			if test.child && !test.helper {
				want = `"final":true,"complete":true,"tokens":{"input":1850,"output":334,"cached":1200}`
			}
			wait("final usage has the coverage of the native stream", func(line string) bool {
				return strings.HasPrefix(line, "report_usage ") && strings.Contains(line, want)
			})
			if slices.ContainsFunc(cloud.Said(), func(line string) bool { return strings.Contains(line, "forged") }) {
				t.Fatal("an agent tool call reached the native usage endpoint")
			}
		})
	}
}

func TestManagedRefresh(t *testing.T) {
	t.Run("resume", func(t *testing.T) { managedRefresh(t, false) })
	t.Run("missing session", func(t *testing.T) { managedRefresh(t, true) })
}

func managedRefresh(t *testing.T, missing bool) {
	r := computer(t, false)
	cloud := fake.NewChat(t)
	cloud.EnableTurns()
	cloud.ReleaseTools("cron", false)
	r.runner.Version = "test"
	r.write(".claude/version", "2.1.358 (Claude Code)")
	r.job.Address = cloud.Address("FIRSTKEY")
	r.host.base = cloud.URL
	r.start()
	list := func() string {
		return r.do(map[string]any{"request": map[string]any{"subtype": "mcp_message", "server_name": "cloudready", "message": map[string]any{"jsonrpc": "2.0", "id": 7, "method": "tools/list", "params": map[string]any{}}}})
	}
	wait := func(what string) {
		fake.Eventually(t, what, func() bool { return strings.Contains(strings.Join(cloud.Said(), "\n"), what) })
	}
	cloud.Say("Original")
	wait(`"state":"started","delivery":"delivery-1"`)
	if got := list(); !strings.Contains(got, "cron") {
		t.Fatal(got)
	}
	r.says(map[string]any{"type": "system", "subtype": "init", "session_id": "session-1"})
	r.says(map[string]any{"type": "result", "subtype": "success", "terminal_reason": "completed", "result": "Done"})
	wait(`"state":"completed"`)
	if missing {
		r.write(".claude/forgot/session-1", "forgotten")
	}
	cloud.ReleaseTools("once", false)
	cloud.Say("Follow up")
	if missing {
		if r.ends() == nil || len(r.starts()) != 2 || strings.Contains(r.file("heard"), "Follow up") || strings.Contains(strings.Join(cloud.Said(), "\n"), "delivery-2") {
			t.Fatal("lost session started the pending delivery")
		}
		return
	}
	wait(`"state":"started","delivery":"delivery-2"`)
	starts := r.starts()
	if len(starts) != 2 || !strings.Contains(strings.Join(starts[1].Args, " "), "--resume session-1") {
		t.Fatalf("starts: %d", len(starts))
	}
	if got := list(); !strings.Contains(got, "retry") {
		t.Fatal(got)
	}
	if strings.Count(r.file("heard"), "Follow up") != 1 {
		t.Fatal(r.file("heard"))
	}
}

// CloudReady would show the agent as idle while its subagents work, because its turn is over.
func TestManagedClaudeReportsSubagentsAfterItsTurn(t *testing.T) {
	for _, old := range []bool{false, true} {
		r := computer(t, false)
		cloud := fake.NewChat(t)
		cloud.EnableTurns()
		if old {
			cloud.NoBackground()
		}
		r.runner.Version = "test"
		r.write(".claude/version", "2.1.358 (Claude Code)")
		r.job.Address = cloud.Address("FIRSTKEY")
		r.host.base = cloud.URL
		r.start()
		states := func() (all []string) {
			for _, said := range cloud.Said() {
				if rest, ok := strings.CutPrefix(said, "report_turn "); ok {
					_, state, _ := strings.Cut(rest, `"state":"`)
					state, _, _ = strings.Cut(state, `"`)
					all = append(all, state)
				}
			}
			return all
		}
		wait := func(what string, want ...string) {
			t.Helper()
			fake.Eventually(t, what, func() bool { return slices.Equal(states(), want) })
		}
		task := func(kind, id, is string) {
			r.says(map[string]any{"type": "system", "subtype": kind, "task_id": id, "task_type": is, "is_backgrounded": true, "status": "completed"})
		}
		cloud.Say("Plan it")
		wait("the turn starts", "started")
		task("task_started", "server", "local_bash")
		task("task_started", "planner", "local_agent")
		if old {
			r.says(map[string]any{"type": "result", "subtype": "success", "terminal_reason": "completed", "result": "It plans"})
			wait("an older CloudReady hears only of the turn", "started", "completed")
			continue
		}
		wait("a subagent works", "started", "background")
		r.says(map[string]any{"type": "result", "subtype": "success", "terminal_reason": "completed", "result": "It plans"})
		wait("the turn ends and the subagent goes on", "started", "background", "completed")
		task("task_started", "reader", "local_agent")
		task("task_notification", "planner", "")
		fake.Never(t, "it is over while another one works", func() bool { return slices.Contains(states(), "background_over") })
		task("task_notification", "reader", "")
		fake.Eventually(t, "the last one is over, although a command still runs", func() bool { return slices.Contains(states(), "background_over") })
	}
}
