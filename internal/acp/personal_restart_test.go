package acp_test

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/protocol"
)

// Use a persistent fixture transport so the second process must resume the
// first thread with the newly saved Chat effort before accepting more work.
func TestCodexPolicyRefreshOnPersistentRestart(t *testing.T) {
	r := codexHere(t, false, "--policy", "--startup-notifications")
	r.Job().Policy = personalPolicy("test-model", "low")
	r.Job().Role = protocol.ChatRole
	var generation atomic.Int64
	r.Job().Refresh = func(context.Context) (*protocol.Policy, error) {
		revision := generation.Load() + 1
		effort := "low"
		if revision == 2 {
			effort = "medium"
		}
		p := personalPolicy("test-model", effort)
		p.Revision = revision
		return p, nil
	}
	r.Job().NewRun = func() (string, int64) { n := generation.Add(1); return fmt.Sprintf("run_%d", n), n }
	reports := make(chan protocol.Runtime, 4)
	r.Job().Report = func(m protocol.Runtime) { reports <- m }
	check := func(n int64, effort string) {
		t.Helper()
		select {
		case m := <-reports:
			if m.State != "verified" || m.Revision != n || m.Generation != n || m.Effort != effort || m.RequestedEffort != effort || m.Role != protocol.ChatRole {
				t.Fatalf("incorrect runtime %+v", m)
			}
		case <-time.After(10 * time.Second):
			t.Fatal("no runtime on restart", r.Logged())
		}
		msg := fmt.Sprintf("verified_turn_%d", n)
		r.Say("quill say " + msg)
		r.Answers(msg)
	}
	r.Start()
	check(1, "low")
	before := r.Sessions()[0]
	r.Again()
	check(2, "medium")
	for _, id := range r.Sessions() {
		if id != before {
			t.Fatal("session history lost during restart")
		}
	}
}

func TestPreflightRequiresThePreviousSession(t *testing.T) {
	r := codexHere(t, false, "--policy")
	r.Job().Policy = personalPolicy("test-model", "low")
	r.Job().Role = protocol.ChatRole
	r.Job().Resume = "missing-rollout"
	if err := r.Verify(); err == nil || err.Error() != "the provider cannot recover this session" {
		t.Fatal("missing session was not held", err)
	}
}
