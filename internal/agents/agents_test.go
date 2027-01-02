package agents

import (
	"fmt"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

func TestAnywhere(t *testing.T) {
	for _, one := range []struct {
		by      string
		sandbox protocol.Sandbox
		want    bool
	}{{"", protocol.SandboxOff, true}, {"", protocol.SandboxOn, false}, {"", protocol.SandboxNone, false}, {"", "", false},
		{"Nora Lindqvist", protocol.SandboxOff, false}, {"Nora Lindqvist", protocol.SandboxOn, false}, {"Nora Lindqvist", protocol.SandboxNone, false}} {
		if got := (Job{By: one.by, Sandbox: one.sandbox}).Anywhere(); got != one.want {
			t.Errorf("%q with the sandbox %q: %v", one.by, one.sandbox, got)
		}
	}
}

func TestJobRuntime(t *testing.T) {
	base := Job{Start: "start_1", Kind: settings.Kind{ID: "codex"}, Request: "req_1"}
	got := base.Runtime("run_1", 0, "verified")
	if got.Start != "start_1" || got.Run != "run_1" || got.Provider != "codex" || got.Role != protocol.ChatRole || got.Generation != 1 || got.Revision != 0 || got.State != "verified" || got.Request != "req_1" {
		t.Fatalf("without policy: %+v", got)
	}
	base.Policy = &protocol.Policy{Revision: 7}
	base.Role = protocol.PlanningRole
	got = base.Runtime("run_2", 3, "waiting")
	if got.Revision != 7 || got.Role != protocol.PlanningRole || got.Generation != 3 || got.State != "waiting" {
		t.Fatalf("with policy: %+v", got)
	}
}

func TestModelIDs(t *testing.T) {
	models := make([]protocol.ModelEntry, 65)
	for i := range models {
		models[i] = protocol.ModelEntry{ID: fmt.Sprintf("m-%d", i)}
	}
	got := ModelIDs(models)
	if len(got) != 64 || got[0] != "m-0" || got[63] != "m-63" {
		t.Fatalf("len=%d first=%q last=%q", len(got), got[0], got[len(got)-1])
	}
	if empty := ModelIDs(nil); empty != nil {
		t.Fatalf("nil input gave %v", empty)
	}
}
