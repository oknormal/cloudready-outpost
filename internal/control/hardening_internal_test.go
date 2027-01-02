package control

import (
	"context"
	"testing"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/journal"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

// TestRestartAndPolicyApplyDoNotDeadlockOrOverwriteBackChannel verifies that
// a settings Restart racing with a policy Apply never overwrites a.back or
// deadlocks restartNext.
func TestRestartAndPolicyApplyDoNotDeadlockOrOverwriteBackChannel(t *testing.T) {
	c, a, v, program := preferenceControl(t)
	c.config.Journal = journal.Open(t.TempDir() + "/log")
	c.changed = make(chan struct{})
	a.gone = make(chan struct{})
	a.product = protocol.Product{ID: "prod_1", Name: "Shop"}
	c.wanted = []protocol.ForProduct{{ID: "prod_1", Name: "Shop", Work: protocol.Open}}
	a.settings = settings.Defaults()
	c.settings = settings.Defaults()
	c.settings.Permissions.Deploy = protocol.Never // makes c.earlier(a) == true

	// Start a settings restart on a (sets a.due = true, a.anew = true, a.back = back1).
	c.mu.Lock()
	a.due = true
	c.restarts = true
	c.mu.Unlock()

	restartDone := make(chan bool, 1)
	go func() {
		restartDone <- c.restartNext()
	}()

	// Wait until restartNext has created a.back and cancelled the first program.
	deadline := time.Now().Add(2 * time.Second)
	for {
		c.mu.Lock()
		back1 := a.back
		c.mu.Unlock()
		if back1 != nil && program.Err() != nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("restartNext did not enter wait")
		}
		time.Sleep(2 * time.Millisecond)
	}

	// Queue a policy Apply while settings restart is in flight.
	// It must NOT overwrite a.back or launch a concurrent preflight yet.
	c.mu.Lock()
	backBefore := a.back
	c.applyPolicy(nil, protocol.Apply{Start: a.start, Request: "req_apply", Policy: testPolicy(2, "medium"), Runs: []string{"run_one"}})
	backAfter := a.back
	c.mu.Unlock()
	if backBefore != backAfter {
		t.Fatal("applyPolicy overwrote restartNext's a.back channel")
	}
	select {
	case <-v.begun:
		t.Fatal("applyPolicy started preflight while settings restart was in flight")
	default:
	}

	// Complete the settings restart by simulating host.Running on the new program.
	nextProg, nextEnd := context.WithCancel(t.Context())
	defer nextEnd()
	c.mu.Lock()
	a.anew = false
	a.end = nextEnd
	c.mu.Unlock()
	h := host{c: c, a: a, ctx: nextProg}
	h.Running("sess_restarted")

	// restartNext MUST wake up cleanly (no orphaned channel deadlock).
	select {
	case <-restartDone:
	case <-time.After(2 * time.Second):
		t.Fatal("restartNext deadlocked waiting on orphaned a.back")
	}

	// Now that settings restart finished, host.Running triggered applyIfSafe,
	// so the queued policy Apply starts its preflight cleanly.
	select {
	case j := <-v.begun:
		if j.Policy.Revision != 2 {
			t.Fatalf("unexpected preflight revision: %d", j.Policy.Revision)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("queued policy apply did not resume after settings restart completed")
	}
	v.result <- nil
	answerCurrent(t, c, a, 2)
	c.working.Wait()

	// Also verify nil policy in Inspect and Apply never panics.
	c.mu.Lock()
	impact := policyImpact(a, protocol.Inspect{Start: a.start, Request: "req_nil", Policy: nil})
	c.applyPolicy(nil, protocol.Apply{Start: a.start, Request: "req_nil", Policy: nil, Runs: []string{"run_one"}})
	c.mu.Unlock()
	if impact.Why == "" {
		t.Fatal("expected error detail for nil Inspect policy")
	}
}

// TestRestartNextRespectsInFlightApplyBackChannel verifies the reverse race:
// if an Apply restart already owns a.anew and a.back, restartNext waits on
// that existing channel instead of overwriting it.
func TestRestartNextRespectsInFlightApplyBackChannel(t *testing.T) {
	c, a, _, _ := preferenceControl(t)
	c.config.Journal = journal.Open(t.TempDir() + "/log")
	c.changed = make(chan struct{})
	a.gone = make(chan struct{})
	a.settings = settings.Defaults()
	c.settings = settings.Defaults()
	c.settings.Permissions.Deploy = protocol.Never

	applyBack := make(chan struct{})
	c.mu.Lock()
	a.due = true
	a.anew = true
	a.back = applyBack
	c.mu.Unlock()

	done := make(chan bool, 1)
	go func() { done <- c.restartNext() }()

	time.Sleep(15 * time.Millisecond)
	c.mu.Lock()
	same := a.back == applyBack
	c.mu.Unlock()
	if !same {
		t.Fatal("restartNext overwrote apply's in-flight a.back channel")
	}
	close(applyBack)
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("restartNext did not unblock when applyBack closed")
	}
}

func TestTheNamesOfSeveralAgentsOfAProduct(t *testing.T) {
	now := time.Now()
	today := time.Date(now.Year(), now.Month(), now.Day(), 14, 5, 9, 0, time.Local)
	c := &Control{settings: settings.Settings{Products: []settings.Product{{ID: "prod_1", Name: "Shop"}}}}
	begins := func(product, kind string, at time.Time) *agent {
		start := "start_" + string(rune('a'+len(c.live)))
		a := &agent{start: start, by: "Product", whose: start, product: protocol.Product{ID: product, Name: "Ledger"}, kind: settings.Kind{Name: kind}, since: at}
		c.live = append(c.live, a)
		return a
	}
	is := func(a *agent, want string) {
		t.Helper()
		if got := c.calls(a); got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}
	first := begins("prod_1", "Claude Code", today)
	begins("prod_1", "Codex", today)
	other := begins("prod_2", "Claude Code", today)
	is(first, "Claude Code in Shop")
	is(other, "Claude Code in Ledger")

	begins("prod_1", "Claude Code", today.Add(-time.Hour))
	yesterday := begins("prod_1", "Claude Code", today.AddDate(0, 0, -1))
	is(first, "Claude Code in Shop, since 14:05")
	is(yesterday, "Claude Code in Shop, since "+yesterday.since.Format("Jan 2")+", 14:05")
	begins("prod_1", "Claude Code", today.Add(20*time.Second))
	is(first, "Claude Code in Shop, since 14:05:09")
	if got := (Yours{Called: c.calls(first)}).Who(); got != "Claude Code in Shop, since 14:05:09," {
		t.Error(got)
	}

	c.settings.Products = append(c.settings.Products, settings.Product{ID: "prod_2", Name: "Shop"})
	is(other, "Claude Code in Shop (prod_2)")

	c.live = []*agent{{start: "start_a", by: "Nora", whose: "person_nora"}, {start: "start_b"}}
	is(c.live[0], "")
	is(c.live[1], "")
}
