package claude

import (
	"slices"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

func TestChatStartupPreferencesApplyToClaudeArgumentsWithoutBlocking(t *testing.T) {
	// Unconfigured chat startup defaults to medium effort.
	defaultArgs, err := arguments(agents.Job{Kind: settings.Kind{ID: protocol.ClaudeCode}}, t.TempDir(), "", "", "", true)
	if err != nil {
		t.Fatalf("default chat startup failed: %v", err)
	}
	if i := slices.Index(defaultArgs, "--effort"); i < 0 || defaultArgs[i+1] != "medium" {
		t.Fatalf("expected default chat startup --effort medium, got %v", defaultArgs)
	}

	p := &protocol.Policy{
		Schema:   2,
		Revision: 3,
		Blocks:   []protocol.ModelBlock{{Kind: "exact", ID: "claude-sonnet-4-6"}},
		Providers: map[string]map[protocol.Role]protocol.RoleChoice{
			protocol.ClaudeCode: {
				protocol.ChatRole:      {Model: &protocol.ModelChoice{ID: "claude-sonnet-4-6"}, Effort: "high"},
				protocol.ExecutionRole: {Model: &protocol.ModelChoice{ID: "claude-opus-4-6"}, Effort: "high"},
			},
		},
	}
	args, err := arguments(agents.Job{Kind: settings.Kind{ID: protocol.ClaudeCode}, Policy: p}, t.TempDir(), "", "", "", true)
	if err != nil {
		t.Fatalf("chat startup failed closed: %v", err)
	}
	if i := slices.Index(args, "--model"); i < 0 || args[i+1] != "claude-sonnet-4-6" {
		t.Fatalf("expected chat startup --model, got %v", args)
	}
	if i := slices.Index(args, "--effort"); i < 0 || args[i+1] != "high" {
		t.Fatalf("expected chat startup --effort high, got %v", args)
	}
	// Helpers do not inherit chat startup model/effort overrides.
	helperArgs, err := arguments(agents.Job{Kind: settings.Kind{ID: protocol.ClaudeCode}, Policy: p, Helps: "Codex"}, t.TempDir(), "", "", "", false)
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

func TestClaudeVerifyValidatesCatalogAndReportsVerified(t *testing.T) {
	r := computer(t, false)
	r.write(".claude/models.json", `{"models":[{"value":"claude-sonnet-4-6","resolvedModel":"claude-sonnet-4-6","displayName":"Claude Sonnet 4.6","supportedEffortLevels":["low","medium","high"]},{"value":"claude-haiku-4-5","resolvedModel":"claude-haiku-4-5","displayName":"Claude Haiku 4.5","supportedEffortLevels":["low"]}]}`)
	r.job.Kind = settings.Kind{ID: protocol.ClaudeCode, Name: "Claude Code", Way: settings.WayOwn, On: true}

	makePolicy := func(rev int64, chat protocol.RoleChoice) *protocol.Policy {
		fallback := protocol.RoleChoice{Model: &protocol.ModelChoice{Tier: "flagship"}, Effort: "medium"}
		return &protocol.Policy{
			Schema:   2,
			Revision: rev,
			Roles:    protocol.RoleChoices{Chat: fallback, Planning: fallback, Execution: fallback},
			Blocks:   []protocol.ModelBlock{},
			Providers: map[string]map[protocol.Role]protocol.RoleChoice{
				protocol.ClaudeCode: {protocol.ChatRole: chat},
			},
		}
	}

	t.Run("valid model and effort", func(t *testing.T) {
		job := r.job
		job.Role = protocol.ChatRole
		job.Policy = makePolicy(5, protocol.RoleChoice{Model: &protocol.ModelChoice{ID: "claude-sonnet-4-6"}, Effort: "medium"})
		job.NewRun = func() (string, int64) { return "run_claude_ok", 1 }
		var reported []protocol.Runtime
		job.Report = func(m protocol.Runtime) { reported = append(reported, m) }
		if err := r.runner.Verify(t.Context(), job, r.host); err != nil {
			t.Fatalf("Verify failed for valid choice: %v", err)
		}
		if len(reported) != 1 {
			t.Fatalf("expected 1 verified report, got %d", len(reported))
		}
		got := reported[0]
		if got.State != "verified" || got.Provider != protocol.ClaudeCode || got.Role != protocol.ChatRole || got.Revision != 5 ||
			got.Model != "claude-sonnet-4-6" || got.Effort != "medium" || got.RequestedModel != "claude-sonnet-4-6" || got.RequestedEffort != "medium" {
			t.Fatalf("unexpected verified report: %+v", got)
		}
	})

	t.Run("invalid model fails without verified report", func(t *testing.T) {
		job := r.job
		job.Role = protocol.ChatRole
		job.Policy = makePolicy(6, protocol.RoleChoice{Model: &protocol.ModelChoice{ID: "claude-nonexistent"}, Effort: "medium"})
		var reported []protocol.Runtime
		job.Report = func(m protocol.Runtime) { reported = append(reported, m) }
		err := r.runner.Verify(t.Context(), job, r.host)
		if err == nil || !slices.Contains([]bool{true}, len(err.Error()) > 0) {
			t.Fatal("expected Verify to fail for nonexistent model")
		}
		if got := err.Error(); got != `Model "claude-nonexistent" is not available in Claude Code` {
			t.Fatalf("unexpected error for invalid model: %q", got)
		}
		if len(reported) != 0 {
			t.Fatalf("unexpected report on invalid model: %+v", reported)
		}
	})

	t.Run("unsupported effort fails without verified report", func(t *testing.T) {
		job := r.job
		job.Role = protocol.ChatRole
		job.Policy = makePolicy(7, protocol.RoleChoice{Model: &protocol.ModelChoice{ID: "claude-haiku-4-5"}, Effort: "high"})
		var reported []protocol.Runtime
		job.Report = func(m protocol.Runtime) { reported = append(reported, m) }
		err := r.runner.Verify(t.Context(), job, r.host)
		if err == nil {
			t.Fatal("expected Verify to fail for unsupported effort")
		}
		if got := err.Error(); got != `Claude Code model "claude-haiku-4-5" does not support reasoning effort "high"` {
			t.Fatalf("unexpected error for unsupported effort: %q", got)
		}
		if len(reported) != 0 {
			t.Fatalf("unexpected report on unsupported effort: %+v", reported)
		}
	})
}
