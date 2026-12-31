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
