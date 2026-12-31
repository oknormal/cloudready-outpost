package agents

import (
	"context"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

func TestLegacyRelaunchSeesFirstSavedPolicy(t *testing.T) {
	for _, kind := range []settings.Kind{{ID: "claude-code", Way: settings.WayOwn}, {ID: "another-agent"}} {
		var saved *protocol.Policy
		var report protocol.Runtime
		job := Job{Kind: kind, Refresh: func(context.Context) (*protocol.Policy, error) { return saved, nil }, Report: func(r protocol.Runtime) { report = r }}
		if err := job.CheckLegacy(t.Context()); err != nil {
			t.Fatal(err)
		}
		c := protocol.RoleChoice{Model: &protocol.ModelChoice{ID: "allowed"}, Effort: "low"}
		saved = &protocol.Policy{Revision: 1, Roles: protocol.RoleChoices{Chat: c, Planning: c, Execution: c}}
		if job.CheckLegacy(t.Context()) == nil || report.State != "unsupported" || report.Revision != 1 {
			t.Fatal("relaunch bypassed the new policy", report)
		}
		job.Parent = "run_parent"
		job.Role = protocol.PlanningRole
		if job.CheckLegacy(t.Context()) == nil || report.Parent != job.Parent || report.Role != job.Role {
			t.Fatal("helper bypassed the new policy", report)
		}
	}
}
