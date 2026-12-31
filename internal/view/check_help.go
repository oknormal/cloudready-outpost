package view

import (
	"fmt"
	"strings"

	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/control"
	"github.com/oknormal/cloudready-outpost/internal/known"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

// Keep remediation in the presentation layer so SSH and the window agree.
func checkHelp(c agents.TestCheck, step control.Step) string {
	if c.State != "blocked" && c.State != "asked" && c.State != "failed" && c.State != "unknown" || c.Detail == "Not tested." {
		return c.Detail
	}
	if step == control.LoggedOut && c.State == "failed" {
		return "Complete the sign-in steps below, then test again."
	}
	var fix string
	switch c.ID {
	case "start":
		fix = "Check that the command runs as the Outpost user and supports the selected protocol. Correct the command and test again."
	case "reply":
		fix = "Try the command in the server terminal. It must read a message and print an answer without prompting."
	case "tools":
		fix = "Allow the cloudready MCP server and its reply tool, then test again."
	case "edit":
		fix = "For unattended editing, allow project file edits in Outpost and in the agent’s approval settings."
	case "command":
		fix = "Check Run commands in Outpost. Add only the commands you trust to the agent’s approval allowlist."
	case "resume":
		fix = "Check that the agent can save and load sessions. If it cannot, use an agent with session recovery or start a fresh chat after a restart."
	case "steer":
		fix = "Check CloudReady tool access and test again. Messages can still wait for the next turn."
	case "limit":
		fix = "Check the reset time with the provider or use an agent that reports usage limits."
	default:
		fix = "Check the agent’s setup in the server terminal and test again."
	}
	return strings.TrimSpace(c.Detail + " " + fix)
}

func limitation(c agents.TestCheck) bool {
	switch c.State {
	case "asked", "blocked", "failed", "unsupported", "unknown", "queued":
		return c.Detail != "Not tested."
	}
	return false
}

func agentHelp(c agents.TestCheck, step control.Step, k settings.Kind) string {
	if !limitation(c) {
		return c.Detail
	}
	if step == control.LoggedOut {
		return checkHelp(c, step)
	}
	if k.Way == settings.WayReplies && c.State == "unsupported" {
		return "This command only replies. Use the agent’s ACP command if available, then test again."
	}
	if a := known.Of(k); a != nil && a.ID == "gemini" {
		switch c.ID {
		case "limit":
			return "Gemini CLI didn’t report a reset time over ACP. Check /stats in an interactive Gemini session. Changing permissions won’t add this information."
		case "edit":
			return checkHelp(c, step) + " In Gemini, allow write_file and replace for trusted work."
		case "command":
			return checkHelp(c, step) + " In Gemini, restrict run_shell_command rules to the exact commands you reviewed."
		case "tools":
			return "Gemini didn’t complete the CloudReady MCP check. Check whether Gemini allows the MCP server in the temporary test folder."
		}
	}
	if c.State == "unsupported" {
		return strings.TrimSpace(c.Detail + " Check whether an updated connector supports this feature.")
	}
	return checkHelp(c, step)
}

// Only include fixed text and known agent names. Commands, paths, error output
// and credentials never go into the suggested prompt.
func improvementPrompt(c agents.TestCheck, k settings.Kind) string {
	if !limitation(c) {
		return ""
	}
	if a := known.Of(k); a != nil && a.ID == "gemini" && k.Way != settings.WayReplies && (c.ID == "limit" || c.ID == "command" || c.ID == "edit" || c.ID == "tools") {
		return ""
	}
	goal := map[string]string{"start": "start without a monitor or browser", "reply": "accept a message and reply without an interactive terminal", "command": "run trusted project commands without repeated prompts, keeping dangerous commands gated", "edit": "create and edit project files without repeated prompts", "tools": "discover the cloudready MCP server and call its reply tool", "limit": "report the quota reset time to Outpost", "steer": "accept a follow-up during an active turn without cancelling it", "resume": "resume an existing session after a restart"}[c.ID]
	if goal == "" {
		return ""
	}
	name := "this agent"
	if a := known.Of(k); a != nil {
		name = a.Name
	}
	return "I use " + name + " with CloudReady Outpost on a headless server. How can I " + goal + "? Check the installed version and give the smallest supported change and a verification step. If unsupported, explain the fallback. Keep safeguards in place and make no changes."
}

// Build the clipboard report from known labels and fixes only. Even displayed
// labels and error details can contain agent output, paths or credentials.
func testProblems(t control.Trial) string {
	labels := map[string]string{
		"start": "Start the agent", "reply": "Reply without a terminal", "tools": "Use CloudReady tools",
		"edit": "File editing", "command": "Command access", "resume": "Continue after a restart",
		"steer": "Accepts message steering", "limit": "Report usage limit resets",
	}
	outcomes := map[string]string{"asked": "Asked", "blocked": "Blocked", "failed": "Failed", "unsupported": "Unsupported", "unknown": "Not verified", "queued": "Queued"}
	var issues []string
	for _, c := range t.Checks {
		for _, row := range c.Commands {
			switch row.Label {
			case "pwd", "git status", "git diff --check", "outpost version", "outpost status", "outpost agents", "outpost folders", "outpost agents test gemini":
				if outcome := outcomes[row.State]; outcome != "" {
					scope := ""
					if row.PolicyOnly {
						scope = " (policy only)"
					}
					issues = append(issues, "- "+row.Label+scope+": "+outcome)
				}
			}
		}
		if !limitation(c) || labels[c.ID] == "" {
			continue
		}
		// Strip all free text before asking for the standard remediation.
		safe := agents.TestCheck{ID: c.ID, State: c.State}
		fix := agentHelp(safe, t.Step, t.Kind)
		if c.State == "queued" {
			fix = "Messages arrive at the next CloudReady tool call or wait for the next turn. Check whether the connector supports immediate steering."
		}
		issues = append(issues, fmt.Sprintf("- %s: %s. %s", labels[c.ID], outcomes[c.State], fix))
	}
	if len(issues) == 0 {
		return ""
	}
	name := "this agent"
	if a := known.Of(t.Kind); a != nil {
		name = a.Name
	}
	return "Help me troubleshoot " + name + " in CloudReady Outpost. These are the problems observed so far in its agent test; other checks may still be running. Check the installed version and explain the smallest supported fixes and how to verify them. If a feature is unsupported, explain the fallback. Keep safeguards in place and make no changes. Do not request or include credentials, tokens, private paths, commands with secrets, or raw logs.\n\n" + strings.Join(issues, "\n")
}
