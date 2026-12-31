package acp

import (
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
)

func TestEffectiveAccess(t *testing.T) {
	for mode, want := range map[protocol.Permission]string{protocol.Never: "blocked", protocol.Ask: "asked", protocol.Allow: "passed"} {
		t.Run(want, func(t *testing.T) {
			r := computer(t, false)
			r.job.Settings.Permissions.Commands = mode
			r.job.Settings.Permissions.Edit = mode
			checks := map[string]agents.TestCheck{}
			r.job.TestCheck = func(c agents.TestCheck) { checks[c.ID] = c }
			if _, err := r.runner.Test(t.Context(), r.job, func(string) {}); err != nil {
				t.Fatal(err)
			}
			for _, id := range []string{"command", "edit"} {
				if checks[id].State != want {
					t.Errorf("%s want %s got %+v", id, want, checks[id])
				}
			}
		})
	}
}
