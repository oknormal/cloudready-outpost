package view

import (
	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/control"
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
		fix = "Wait for the current turn to finish before sending another message, or use an agent that supports mid-turn messages."
	case "limit":
		fix = "Check the reset time with the provider or use an agent that reports usage limits."
	default:
		fix = "Check the agent’s setup in the server terminal and test again."
	}
	return strings.TrimSpace(c.Detail + " " + fix)
}
