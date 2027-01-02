package control

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/link"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

func testPolicy(rev int64, effort string) *protocol.Policy {
	c := protocol.RoleChoice{Model: &protocol.ModelChoice{ID: "test-model"}, Effort: effort}
	return &protocol.Policy{Revision: rev, Roles: protocol.RoleChoices{Chat: c, Planning: c, Execution: c}, Providers: map[string]map[protocol.Role]protocol.RoleChoice{}, Blocks: []protocol.ModelBlock{}}
}

type preferenceVerifier struct {
	begun  chan agents.Job
	result chan error
}

func (v *preferenceVerifier) Run(context.Context, agents.Job, agents.Host) error { return nil }
func (v *preferenceVerifier) Told(context.Context, agents.Job) (string, error)   { return "", nil }
func (v *preferenceVerifier) Verify(ctx context.Context, j agents.Job, h agents.Host) error {
	v.begun <- j
	select {
	case err := <-v.result:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}
func preferenceControl(t *testing.T) (*Control, *agent, *preferenceVerifier, context.Context) {
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	program, end := context.WithCancel(ctx)
	t.Cleanup(end)
	v := &preferenceVerifier{make(chan agents.Job, 3), make(chan error, 3)}
	a := &agent{start: "start_one", role: protocol.ChatRole, policy: testPolicy(1, "low"), kind: settings.Kind{ID: "codex", Way: settings.WayCodex}, settings: settings.Defaults(), ctx: ctx, end: end, state: protocol.Running, generation: 1, runtime: &protocol.Runtime{Start: "start_one", Run: "run_one", Provider: "codex", Role: protocol.ChatRole, Revision: 1, Generation: 1, Model: "test-model", Effort: "low", State: "verified"}, catalog: []agents.ModelInfo{{ID: "test-model", Canonical: "test-model", Efforts: []string{"low", "medium"}}}}
	c := &Control{live: []*agent{a}, out: link.NewOutbox(), speaks: protocol.Preferences, config: Config{Runner: v}}
	return c, a, v, program
}
func TestPolicyReplacementPreservesSessionOnFailedPreflight(t *testing.T) {
	c, a, v, program := preferenceControl(t)
	c.mu.Lock()
	c.applyPolicy(nil, protocol.Apply{Start: a.start, Request: "request_apply", Policy: testPolicy(2, "medium"), Runs: []string{"run_one"}})
	c.mu.Unlock()
	j := <-v.begun
	if j.Policy.Revision != 2 || !j.Preflight {
		t.Fatal("wrong preflight", j)
	}
	if program.Err() != nil {
		t.Fatal("current session ended before preflight")
	}
	v.result <- errors.New("model unavailable")
	c.working.Wait()
	c.mu.Lock()
	defer c.mu.Unlock()
	if program.Err() != nil || a.policy.Revision != 1 || a.apply != nil || a.runtime.Run != "run_one" {
		t.Fatal("failed preflight replaced current session")
	}
}
func TestPolicyReplacementDefersAndRejectsStaleUpdates(t *testing.T) {
	c, a, v, program := preferenceControl(t)
	c.mu.Lock()
	a.working = true
	c.applyPolicy(nil, protocol.Apply{Start: a.start, Request: "request_new", Policy: testPolicy(3, "medium"), Runs: []string{"run_one"}})
	c.applyPolicy(nil, protocol.Apply{Start: a.start, Request: "request_old", Policy: testPolicy(2, "low"), Runs: []string{"run_one"}})
	if a.apply.policy.Revision != 3 {
		t.Fatal("stale revision replaced pending")
	}
	select {
	case <-v.begun:
		t.Fatal("busy session preflighted")
	default:
	}
	a.working = false
	c.applyIfSafe(a)
	c.mu.Unlock()
	<-v.begun
	v.result <- nil
	answerCurrent(t, c, a, 3)
	c.working.Wait()
	c.mu.Lock()
	defer c.mu.Unlock()
	if program.Err() == nil || a.policy.Revision != 3 || !a.anew || a.policyRequest != "request_new" || a.replaces != "run_one" {
		t.Fatal("safe verified replacement was not scheduled")
	}
}
func TestPolicyImpactIgnoresStatelessHelpers(t *testing.T) {
	_, a, _, _ := preferenceControl(t)
	a.helpers = []*helper{{kind: a.kind}}
	impact := policyImpact(a, protocol.Inspect{Start: a.start, Request: "request_preview", Policy: testPolicy(2, "medium")})
	if len(impact.Runs) != 1 || !impact.Runs[0].Changed || impact.Why != "" {
		t.Fatalf("bad impact %+v", impact)
	}
}

func TestPolicyReplacementKeepsPausedAgentsPaused(t *testing.T) {
	c, a, v, program := preferenceControl(t)
	c.mu.Lock()
	a.runtime.State = "paused"
	c.applyPolicy(nil, protocol.Apply{Start: a.start, Request: "request_paused", Policy: testPolicy(2, "medium"), Runs: []string{"run_one"}})
	defer c.mu.Unlock()
	if program.Err() != nil || a.runtime.State != "paused" || a.apply == nil || a.anew {
		t.Fatal("paused session was resumed")
	}
	select {
	case <-v.begun:
		t.Fatal("paused session started a replacement")
	default:
	}
}

func TestConcurrentChildrenRefreshIndependently(t *testing.T) {
	c, a, _, ctx := preferenceControl(t)
	h := host{c: c, a: a, ctx: ctx}
	answers := make(chan error, 2)
	for range 2 {
		go func() { _, err := h.refreshPolicy(ctx); answers <- err }()
	}
	deadline := time.Now().Add(time.Second)
	for {
		c.mu.Lock()
		if len(a.refreshes) == 2 {
			for request := range a.refreshes {
				c.received(nil, protocol.Refreshed{Start: a.start, Request: request, Policy: testPolicy(2, "medium")})
			}
			c.mu.Unlock()
			break
		}
		c.mu.Unlock()
		if time.Now().After(deadline) {
			t.Fatal("children overwrote each other's policy refresh")
		}
		time.Sleep(time.Millisecond)
	}
	for range 2 {
		select {
		case err := <-answers:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(time.Second):
			t.Fatal("a child did not receive its refresh")
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(a.refreshes) != 0 {
		t.Fatal("completed refresh was retained")
	}
}

func answerCurrent(t *testing.T, c *Control, a *agent, revision int64) {
	t.Helper()
	stop := time.Now().Add(2 * time.Second)
	for time.Now().Before(stop) {
		c.mu.Lock()
		for request := range a.refreshes {
			c.received(nil, protocol.Refreshed{Start: a.start, Request: request, Policy: testPolicy(revision, "medium")})
			c.mu.Unlock()
			return
		}
		c.mu.Unlock()
		time.Sleep(time.Millisecond)
	}
	t.Fatal("missing last revision check")
}
func TestSaveOnlySupersedesPendingReplacement(t *testing.T) {
	c, a, v, program := preferenceControl(t)
	c.mu.Lock()
	c.applyPolicy(nil, protocol.Apply{Start: a.start, Request: "apply", Policy: testPolicy(2, "medium"), Runs: []string{"run_one"}})
	c.mu.Unlock()
	<-v.begun
	v.result <- nil
	answerCurrent(t, c, a, 3)
	c.working.Wait()
	if a.anew || a.policy.Revision != 1 || a.apply != nil || program.Err() != nil {
		t.Fatal("a newer Save only restarted or changed the active process")
	}
}
func TestLaunchIdentityExpiresAfterReplacement(t *testing.T) {
	c, a, _, ctx := preferenceControl(t)
	h := host{c: c, a: a, ctx: ctx}
	a.policyRequest, a.replaces = "apply", "run_one"
	run, n := h.nextRun()
	r := *a.runtime
	r.State = "verified"
	h.runtime(r)
	if a.runtime.Request != "apply" || a.runtime.Replaces != "run_one" || a.policyRequest != "" || a.replaces != "" {
		t.Fatal("applied identity was lost or retained for a future delivery")
	}
	run2, n2 := h.nextRun()
	if run == run2 || n == n2 || a.runtime.Request != "" || a.runtime.Replaces != "" {
		t.Fatal("ordinary relaunch retained the previous delivery")
	}
}

func TestPauseDuringWorkHoldsPendingApply(t *testing.T) {
	c, a, v, program := preferenceControl(t)
	c.mu.Lock()
	a.product.ID = "sample"
	a.working = true
	c.wanted = []protocol.ForProduct{{ID: a.product.ID, Work: protocol.Open}}
	c.applyPolicy(nil, protocol.Apply{Start: a.start, Request: "apply", Policy: testPolicy(2, "medium"), Runs: []string{"run_one"}})
	c.wanted[0].Work = protocol.Paused
	a.working = false
	c.applyIfSafe(a)
	if program.Err() != nil || a.apply == nil || a.apply.checking || a.anew {
		t.Fatal("paused product started a replacement")
	}
	c.wanted[0].Work = protocol.Open
	c.applyIfSafe(a)
	c.mu.Unlock()
	<-v.begun
	v.result <- nil
	answerCurrent(t, c, a, 2)
	c.working.Wait()
	if !a.anew {
		t.Fatal("did not apply after authorized resume")
	}
}

func TestChatOnlyPolicyImpactIgnoresBlocksAndNonChatRoles(t *testing.T) {
	_, a, _, _ := preferenceControl(t)
	policy := testPolicy(2, "medium")
	policy.Schema = 2
	policy.Providers = map[string]map[protocol.Role]protocol.RoleChoice{}
	inspect := protocol.Inspect{Start: a.start, Request: "check", Policy: policy}
	changed := func() bool {
		t.Helper()
		impact := policyImpact(a, inspect)
		if impact.Why != "" || len(impact.Runs) != 1 {
			t.Fatalf("impact %+v", impact)
		}
		return impact.Runs[0].Changed
	}
	if !changed() {
		t.Fatal("removing an override needs a restart")
	}
	a.policy = nil
	if changed() {
		t.Fatal("untouched default was counted")
	}
	a.policy = policy
	next := *policy
	next.Providers = map[string]map[protocol.Role]protocol.RoleChoice{a.kind.ID: {protocol.ExecutionRole: {Effort: "high"}}}
	inspect.Policy = &next
	if changed() {
		t.Fatal("non-chat role change triggered chat impact")
	}
	inspect.Policy = policy
	a.catalog = append(a.catalog, agents.ModelInfo{ID: "alias", Canonical: a.runtime.Model})
	policy.Blocks = []protocol.ModelBlock{{Kind: "exact", ID: "alias"}}
	if changed() {
		t.Fatal("legacy block triggered chat impact")
	}
}

func TestEffortOnlyRuntimeAndBusyApplyPreserveDefaultModel(t *testing.T) {
	c, a, _, ctx := preferenceControl(t)
	c.speaks = protocol.AccountPolicy
	p := &protocol.Policy{Schema: 2, Revision: 2, Providers: map[string]map[protocol.Role]protocol.RoleChoice{"codex": {protocol.ChatRole: {Effort: "low"}}}, Blocks: []protocol.ModelBlock{}}
	a.policy, a.runtime.RequestedModel = p, ""
	h := host{c: c, a: a, ctx: ctx}
	h.nextRun()
	if a.runtime.RequestedModel != "" || a.runtime.RequestedEffort != "low" {
		t.Fatal("effort-only runtime became pinned", a.runtime)
	}
	a.runtime.Model, a.runtime.Effort, a.runtime.State = "test-model", "low", "verified"
	a.working = true
	next := *p
	next.Revision = 3
	next.Providers = map[string]map[protocol.Role]protocol.RoleChoice{}
	c.applyPolicy(nil, protocol.Apply{Start: a.start, Request: "reset", Policy: &next, Runs: []string{a.runtime.Run}})
	if a.apply == nil || a.apply.checking || a.anew {
		t.Fatal("busy effort-only apply interrupted the run")
	}
}

func TestRefreshWaitsForTheConnection(t *testing.T) {
	type is struct {
		p   *protocol.Policy
		err error
	}
	synctest.Test(t, func(t *testing.T) {
		c, a, _, _ := preferenceControl(t)
		a.reconnected, a.policyRead = make(chan struct{}), true
		state := func(s link.State) {
			c.mu.Lock()
			c.status = link.Status{State: s}
			if s == link.Connected {
				c.reconnectAgents(nil)
			}
			c.mu.Unlock()
		}
		got := make(chan is, 1)
		read := func(ctx context.Context) {
			go func() { p, err := (host{c: c, a: a, ctx: ctx}).refreshPolicy(ctx); got <- is{p, err} }()
			synctest.Wait()
		}

		state(link.Connecting)
		read(t.Context())
		time.Sleep(10 * time.Minute)
		synctest.Wait()
		select {
		case r := <-got:
			t.Errorf("gave up while CloudReady was away: %v", r.err)
			read(t.Context())
		default:
		}
		state(link.Connected)
		time.Sleep(20 * time.Second)
		answerCurrent(t, c, a, 2)
		if r := <-got; r.err != nil || r.p == nil || r.p.Revision != 2 {
			t.Errorf("after it was back: %+v, %v", r.p, r.err)
		}

		// Connected, and no answer: that still ends.
		begun := time.Now()
		read(t.Context())
		if r := <-got; r.err == nil || time.Since(begun) > 31*time.Second {
			t.Errorf("no answer: %+v, %v after %v", r.p, r.err, time.Since(begun))
		}

		// The one that waits is over: that ends it at once, also while CloudReady is away.
		state(link.Connecting)
		ctx, end := context.WithCancel(t.Context())
		read(ctx)
		end()
		if r := <-got; r.err == nil {
			t.Error("went on after its end")
		}
	})
}
