package view

import (
	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/control"
	"strings"
	"testing"
)

func TestCheckFixes(t *testing.T) {
	for id, want := range map[string]string{"start": "command", "reply": "terminal", "tools": "MCP", "edit": "approval", "command": "approval", "resume": "session", "steer": "turn", "limit": "provider"} {
		c := agents.TestCheck{ID: id, State: "failed", Detail: "Failed."}
		if got := checkHelp(c, control.Works); !strings.Contains(got, want) {
			t.Errorf("%s: %s", id, got)
		}
		c.State = "passed"
		if checkHelp(c, control.Works) != c.Detail {
			t.Fatal(id)
		}
	}
}

func TestAgentSpecificHelp(t *testing.T) {
	custom := acp("custom", "Unknown", nil)
	custom.Command = []string{"/private/custom", "secret-argument"}
	for _, id := range []string{"start", "reply", "tools", "command", "edit", "steer", "limit", "resume"} {
		c := agents.TestCheck{ID: id, State: "unsupported", Detail: "secret-detail"}
		prompt := improvementPrompt(c, custom)
		if prompt == "" || strings.Contains(prompt, "secret") || strings.Contains(prompt, "private") {
			t.Fatal(id, prompt)
		}
		c.State = "passed"
		if improvementPrompt(c, custom) != "" {
			t.Fatal(id)
		}
	}
	gemini := acp("gemini", "Gemini CLI", nil)
	c := agents.TestCheck{ID: "limit", State: "unsupported"}
	if !strings.Contains(agentHelp(c, control.Works, gemini), "/stats") || improvementPrompt(c, gemini) != "" {
		t.Fatal(agentHelp(c, control.Works, gemini))
	}
}

func TestCopyProblemsDuringAndAfterTest(t *testing.T) {
	kind := acp("custom", "secret-name", nil)
	kind.Command, kind.Login = []string{"/private/secret-command", "--token=secret-token"}, []string{"/private/secret-login"}
	for _, step := range []control.Step{control.Testing, control.Asking, control.Works, control.Broken, control.LoggedOut, control.Unfit} {
		trial := control.Trial{Kind: kind, Step: step, Said: "secret-output", Checks: []agents.TestCheck{
			{ID: "tools", Label: "secret-label", State: "failed", Detail: "secret-detail"},
			{ID: "edit", Label: "secret-label", State: "blocked", Detail: "secret-path"},
			{ID: "command", State: "asked", Detail: "secret-command"},
			{ID: "resume", State: "unknown"}, {ID: "limit", State: "unsupported"}, {ID: "steer", State: "queued"},
			{ID: "start", State: "passed"}, {ID: "reply", State: "active"},
			{ID: "secret-id", State: "failed", Label: "secret-label", Detail: "secret-detail"},
		}}
		got := TestOf(trial, control.State{}).Problems
		wants := []string{"Help me troubleshoot this agent", "Use CloudReady tools: Failed", "File editing: Blocked", "Command access: Asked", "Continue after a restart: Not verified", "Report usage limit resets: Unsupported", "Accepts message steering: Queued", "project file edits", "allowlist", "make no changes"}
		if step == control.LoggedOut {
			wants = append(wants, "Complete the sign-in steps")
		} else {
			wants = append(wants, "MCP server")
		}
		for _, want := range wants {
			if !strings.Contains(got, want) {
				t.Errorf("%s: report is missing %q: %s", step, want, got)
			}
		}
		for _, never := range []string{"secret-", "/private/", "Start the agent:", "Reply without a terminal:"} {
			if strings.Contains(got, never) {
				t.Errorf("%s: report includes %q: %s", step, never, got)
			}
		}
	}
}

func TestCopyProblemsOmitsHealthyAndUntestedChecks(t *testing.T) {
	for _, status := range []string{"passed", "active", "pending", "", "unexpected"} {
		if got := testProblems(control.Trial{Checks: []agents.TestCheck{{ID: "tools", State: status}}}); got != "" {
			t.Errorf("%s: %s", status, got)
		}
	}
	if got := testProblems(control.Trial{Checks: []agents.TestCheck{{ID: "tools", State: "unknown", Detail: "Not tested."}}}); got != "" {
		t.Fatal(got)
	}
	trial := control.Trial{Kind: acp("gemini", "secret-name", nil), Checks: []agents.TestCheck{{ID: "limit", State: "unsupported", Detail: "secret-detail"}}}
	got := testProblems(trial)
	if !strings.Contains(got, "Gemini CLI") || !strings.Contains(got, "/stats") || strings.Contains(got, "secret-") {
		t.Fatal(got)
	}
}

func TestCommandRowsDuringTest(t *testing.T) {
	q := TestOf(control.Trial{Step: control.Testing, Checks: []agents.TestCheck{{ID: "command", Label: "Command access", State: "active", Detail: "long text", Commands: []agents.CommandCheck{{Label: "pwd", State: "unknown"}, {Label: "git status", State: "active"}, {Label: "outpost status", PolicyOnly: true, State: "pending"}}}}}, control.State{})
	c := q.Checks[0]
	if c.Detail != "" || len(c.Commands) != 3 || !c.Commands[2].PolicyOnly || !strings.Contains(q.Problems, "pwd: Not verified") || strings.Contains(q.Problems, "git status") {
		t.Fatal(q)
	}
}
