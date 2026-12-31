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
