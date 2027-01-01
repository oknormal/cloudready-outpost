package claude

import (
	"slices"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

func TestChatStartupPreferencesApplyToClaudeArgumentsWithoutBlocking(t *testing.T) {
	p := &protocol.Policy{
		Schema:   2,
		Revision: 3,
		Blocks:   []protocol.ModelBlock{{Kind: "exact", ID: "claude-sonnet-4-6"}},
		Providers: map[string]map[protocol.Role]protocol.RoleChoice{
			protocol.ClaudeCode: {
				protocol.ChatRole:      {Model: &protocol.ModelChoice{ID: "claude-sonnet-4-6"}, Effort: "medium"},
				protocol.ExecutionRole: {Model: &protocol.ModelChoice{ID: "claude-opus-4-6"}, Effort: "high"},
			},
		},
	}
	args, err := arguments(agents.Job{Kind: settings.Kind{ID: protocol.ClaudeCode}, Policy: p}, t.TempDir(), "", "", true)
	if err != nil {
		t.Fatalf("chat startup failed closed: %v", err)
	}
	if i := slices.Index(args, "--model"); i < 0 || args[i+1] != "claude-sonnet-4-6" {
		t.Fatalf("expected chat startup --model, got %v", args)
	}
	if i := slices.Index(args, "--effort"); i < 0 || args[i+1] != "medium" {
		t.Fatalf("expected chat startup --effort medium, got %v", args)
	}
	// Helpers do not inherit chat startup model/effort overrides.
	helperArgs, err := arguments(agents.Job{Kind: settings.Kind{ID: protocol.ClaudeCode}, Policy: p, Helps: "Codex"}, t.TempDir(), "", "", false)
	if err != nil {
		t.Fatalf("helper failed closed: %v", err)
	}
	if slices.Contains(helperArgs, "--model") {
		t.Fatalf("helper inherited chat --model: %v", helperArgs)
	}
	if i := slices.Index(helperArgs, "--effort"); i < 0 || helperArgs[i+1] != legacyHelperEffort {
		t.Fatalf("helper did not keep helper effort: %v", helperArgs)
	}
}
