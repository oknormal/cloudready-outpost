package view

import (
	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/control"
	"github.com/oknormal/cloudready-outpost/internal/known"
	"github.com/oknormal/cloudready-outpost/internal/settings"
	"strings"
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
			return checkHelp(c, step) + " Check that Gemini trusts the project and can use the cloudready MCP server."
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
