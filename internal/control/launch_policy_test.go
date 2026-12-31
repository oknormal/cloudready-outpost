package control

import (
	"errors"
	"strings"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

func TestHelperPolicyConflictKeepsItsActionableReason(t *testing.T) {
	job := agents.Job{Kind: settings.Kind{ID: "custom", Way: settings.WayACP}, Role: protocol.ExecutionRole,
		Policy: &protocol.Policy{Schema: 2, Blocks: []protocol.ModelBlock{{Kind: "family", ID: "gpt-6.2"}}}}
	err := agents.PolicyUnsupported(job, "This adapter cannot verify its settings.")
	var failure *agents.Failure
	if !errors.As(err, &failure) {
		t.Fatal("missing policy failure")
	}
	if got := sorry("Custom", "custom", failure).Error(); !strings.Contains(got, "blocked family gpt-6.2") || !strings.Contains(got, "compatible agent") {
		t.Fatal("helper lost its policy conflict", got)
	}
	ordinary := sorry("Custom", "custom", &agents.Failure{Reason: protocol.Other, Err: errors.New("private local error")})
	if strings.Contains(ordinary.Error(), "private local error") {
		t.Fatal("ordinary local error leaked")
	}
}
