package control

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
)

func newRun() string { var b [16]byte; rand.Read(b[:]); return "run_" + hex.EncodeToString(b[:]) }
func (h host) nextRun() (string, int64) {
	h.c.mu.Lock()
	defer h.c.mu.Unlock()
	h.a.generation++
	run := newRun()
	h.a.launchedRun = run
	if h.c.speaksFor(h.a) >= protocol.Preferences {
		if h.a.runtime != nil {
			old := *h.a.runtime
			old.State = "ended"
			if h.a.endedRuns == nil {
				h.a.endedRuns = map[string]protocol.Runtime{}
			}
			if len(h.a.endedRuns) < 64 {
				h.a.endedRuns[old.Run] = old
			}
		}
		m := protocol.Runtime{Start: h.a.start, Run: run, Provider: h.a.kind.ID, Role: h.a.role, Generation: h.a.generation, State: "waiting", Request: h.a.policyRequest, Replaces: h.a.replaces, Detail: "Checking model and reasoning effort before work begins"}
		if h.a.policy != nil {
			m.Revision = h.a.policy.Revision
			choice := h.a.policy.Choice(h.a.kind.ID, h.a.role)
			if choice.Model != nil {
				m.RequestedModel = choice.Model.ID
			}
			m.RequestedEffort = choice.Effort
		}
		h.a.runtime = &m
		h.c.sendFor(h.a, m)
	}
	return run, h.a.generation
}
func (h host) models(models []agents.ModelInfo) {
	h.c.mu.Lock()
	defer h.c.mu.Unlock()
	if h.ctx.Err() == nil {
		h.a.catalog = models
	}
}
func (h host) runtime(m protocol.Runtime) {
	h.c.mu.Lock()
	defer h.c.mu.Unlock()
	if h.ctx.Err() != nil || h.c.speaksFor(h.a) < protocol.Preferences {
		return
	}
	m.Start = h.a.start
	if m.Parent == "" {
		if h.a.launchedRun != "" && (m.Run != h.a.launchedRun || m.Generation != h.a.generation) {
			return
		}
		// A delivery belongs to exactly one replacement.
		m.Request, m.Replaces = h.a.policyRequest, h.a.replaces
		if m.State != "waiting" && m.State != "paused" {
			h.a.policyRequest, h.a.replaces = "", ""
		}
		if h.a.runtime != nil && h.a.runtime.Run != m.Run {
			if h.a.endedRuns == nil {
				h.a.endedRuns = map[string]protocol.Runtime{}
			}
			old := *h.a.runtime
			old.State = "ended"
			if len(h.a.endedRuns) < 64 {
				h.a.endedRuns[old.Run] = old
			}
		}
		h.a.runtime = &m
	}
	h.c.sendFor(h.a, m)
}
func (h host) refreshPolicy(ctx context.Context) (*protocol.Policy, error) {
	return h.currentPolicy(ctx, true)
}
func (h host) currentPolicy(ctx context.Context, adopt bool) (*protocol.Policy, error) {
	c := h.c
	c.mu.Lock()
	if adopt && h.a.generation == 0 && !h.a.policyRead {
		h.a.policyRead = true
		p := h.a.policy
		c.mu.Unlock()
		return p, nil
	}
	if c.speaksFor(h.a) < protocol.Preferences {
		p := h.a.policy
		c.mu.Unlock()
		if p != nil {
			return nil, errors.New("Update Outpost and reconnect to refresh product settings")
		}
		return nil, nil
	}
	request := "request_" + hex.EncodeToString([]byte(newRun()[4:12]))
	result := make(chan *protocol.Policy, 1)
	if h.a.refreshes == nil {
		h.a.refreshes = map[string]chan *protocol.Policy{}
	}
	h.a.refreshes[request] = result
	c.sendFor(h.a, protocol.Refresh{Start: h.a.start, Request: request})
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		delete(h.a.refreshes, request)
		c.mu.Unlock()
	}()
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-time.After(30 * time.Second):
		return nil, errors.New("Product settings could not be refreshed; work remains on hold")
	case p := <-result:
		c.mu.Lock()
		defer c.mu.Unlock()
		if p == nil && h.a.policy != nil {
			return nil, errors.New("A required product policy was missing from the refresh")
		}
		if p != nil && h.a.policy != nil && p.Revision < h.a.policy.Revision {
			return nil, errors.New("The refreshed product settings are stale")
		}
		if !adopt {
			return p, nil
		}
		if p != nil && h.a.policy != nil && p.Revision > h.a.policy.Revision && h.a.policyRequest != "" && h.a.runtime != nil {
			r := *h.a.runtime
			r.Request = h.a.policyRequest
			r.Revision = h.a.policy.Revision
			r.State = "failed"
			r.Detail = "A newer saved revision superseded this update"
			c.sendFor(h.a, r)
			h.a.policyRequest = ""
		}
		h.a.policy = p
		return p, nil
	}
}

type policyApply struct {
	request  string
	policy   *protocol.Policy
	run      string
	checking bool
	ready    bool
}

func (c *Control) inspectPolicy(scope *productLink, m protocol.Inspect) {
	out, _ := c.connectionState(scope)
	out.Put(policyImpact(c.findOn(scope, m.Start), m))
}
func policyImpact(a *agent, m protocol.Inspect) protocol.Impact {
	impact := protocol.Impact{Start: m.Start, Request: m.Request, Runs: []protocol.RunImpact{}}
	if a == nil || a.ctx.Err() != nil {
		impact.Why = "This agent has ended"
		return impact
	}
	appendRun := func(runtime *protocol.Runtime, provider string, role protocol.Role, catalog []agents.ModelInfo, refine *protocol.RoleChoice) {
		if runtime == nil {
			impact.Why = "Some clients have not reported a live run"
			return
		}
		choice, err := agents.Resolve(m.Policy, provider, role, catalog, refine)
		if err != nil {
			impact.Why = protocol.OneLine(err.Error(), 500)
			return
		}
		// Removing an override restores the provider default on restart.
		previous := protocol.RoleChoice{}
		if a.policy != nil {
			previous = a.policy.Choice(provider, role)
		}
		hadModel := previous.Model != nil && *previous.Model != (protocol.ModelChoice{})
		changed := choice.Model != nil && runtime.Model != choice.Model.ID ||
			choice.Model == nil && hadModel ||
			choice.Effort != "" && runtime.Effort != choice.Effort ||
			choice.Effort == "" && previous.Effort != "" ||
			!a.policy.Required(provider, role) && m.Policy.Required(provider, role) ||
			agents.BlockedModel(m.Policy, agents.ModelInfo{ID: runtime.Model, Canonical: runtime.Model}, catalog)
		impact.Runs = append(impact.Runs, protocol.RunImpact{Run: runtime.Run, Role: role, Changed: changed})
	}
	appendRun(a.runtime, a.kind.ID, a.role, a.catalog, nil)
	for _, one := range a.helpers {
		appendRun(one.runtime, one.kind.ID, one.role, one.catalog, one.refine)
	}
	if a.runtime != nil {
		impact.Models = a.runtime.Models
	}
	return impact
}
func (c *Control) applyPolicy(scope *productLink, m protocol.Apply) {
	a := c.findOn(scope, m.Start)
	if a == nil {
		return
	}
	report := func(runtime *protocol.Runtime, role protocol.Role, provider string, refine *protocol.RoleChoice, state, detail string) {
		if runtime == nil {
			return
		}
		r := *runtime
		r.Request, r.Replaces = m.Request, ""
		r.State = state
		r.Detail = detail
		r.Revision = m.Policy.Revision
		target := m.Policy.Choice(provider, role)
		if refine != nil {
			if refine.Model != nil {
				target.Model = refine.Model
			}
			if refine.Effort != "" {
				target.Effort = refine.Effort
			}
		}
		r.RequestedModel = ""
		if target.Model != nil {
			r.RequestedModel = target.Model.ID
		}
		r.RequestedEffort = target.Effort
		c.sendFor(a, r)
	}
	for _, run := range m.Runs {
		if a.policyRequest == m.Request && a.replaces == run {
			continue
		}
		if ended, ok := a.endedRuns[run]; ok {
			report(&ended, ended.Role, ended.Provider, nil, "ended", "This agent has ended")
			continue
		}
		if a.runtime != nil && a.runtime.Run == run {
			if a.ctx.Err() != nil {
				report(a.runtime, a.role, a.kind.ID, nil, "ended", "This agent has ended")
				continue
			}
			if a.policy != nil && m.Policy.Revision < a.policy.Revision || a.apply != nil && m.Policy.Revision < a.apply.policy.Revision {
				report(a.runtime, a.role, a.kind.ID, nil, "failed", "A newer product settings revision is already present")
				continue
			}
			if a.apply != nil && a.apply.request == m.Request {
				continue
			}
			if _, err := agents.Resolve(m.Policy, a.kind.ID, a.role, a.catalog, nil); err != nil {
				report(a.runtime, a.role, a.kind.ID, nil, "unsupported", protocol.OneLine(err.Error(), 500))
				continue
			}
			a.apply = &policyApply{request: m.Request, policy: m.Policy, run: run}
			if a.runtime.State == "paused" || a.state != protocol.Running {
				report(a.runtime, a.role, a.kind.ID, nil, "paused", "Paused agents stay paused until an authorized resume")
			} else {
				report(a.runtime, a.role, a.kind.ID, nil, "waiting", "Waiting for a safe point before applying preferences")
			}
			continue
		}
		for _, one := range a.helpers {
			if one.runtime == nil || one.runtime.Run != run {
				continue
			}
			if one.runtime.Revision > m.Policy.Revision || one.apply != nil && one.apply.policy.Revision > m.Policy.Revision {
				report(one.runtime, one.role, one.kind.ID, one.refine, "failed", "A newer product settings revision is already present")
				break
			}
			if one.apply != nil && one.apply.request == m.Request {
				break
			}
			if _, err := agents.Resolve(m.Policy, one.kind.ID, one.role, one.catalog, one.refine); err != nil {
				report(one.runtime, one.role, one.kind.ID, one.refine, "unsupported", protocol.OneLine(err.Error(), 500))
				break
			}
			one.apply = &policyApply{request: m.Request, policy: m.Policy, run: run}
			report(one.runtime, one.role, one.kind.ID, one.refine, "waiting", "Delegated work is busy; waiting until it ends safely")
			break
		}
	}
	c.applyIfSafe(a)
}

// Recheck the local start gate after a busy agent reaches a safe point. A
// product may have been paused after the server originally queued the change.
func (c *Control) applyHeld(a *agent) bool {
	if a.scope != nil {
		return a.scope.wanted == nil || a.scope.wanted.Work != protocol.Open
	}
	for _, one := range c.wanted {
		if one.ID == a.product.ID {
			return one.Work != protocol.Open
		}
	}
	return a.product.ID != ""
}

// The controller lock is held. Busy work, approvals and descendants must finish first.
func (c *Control) applyIfSafe(a *agent) {
	pending := a.apply
	if pending == nil || c.applyHeld(a) || a.ctx.Err() != nil || a.working || a.left || len(a.helpers) > 0 || len(a.asks) > 0 || len(a.needs) > 0 || a.state != protocol.Running || a.runtime != nil && a.runtime.State == "paused" {
		return
	}
	if a.runtime == nil || a.runtime.Run != pending.run {
		a.apply = nil
		return
	}
	if a.policy != nil && pending.policy.Revision < a.policy.Revision {
		if a.runtime != nil {
			r := *a.runtime
			r.Request, r.Replaces = pending.request, ""
			r.Revision = pending.policy.Revision
			r.State = "failed"
			r.Detail = "A newer saved revision superseded this update"
			c.sendFor(a, r)
		}
		a.apply = nil
		return
	}
	if !pending.ready {
		if pending.checking {
			return
		}
		pending.checking = true
		verifier, ok := c.config.Runner.(agents.Verifier)
		if !ok {
			r := *a.runtime
			r.Request, r.Replaces = pending.request, ""
			r.State = "unsupported"
			r.Detail = "This provider cannot check a replacement safely"
			r.Revision = pending.policy.Revision
			c.sendFor(a, r)
			a.apply = nil
			return
		}
		ctx, cancel := context.WithTimeout(a.ctx, 60*time.Second)
		job := agents.Job{Start: a.start, Resume: a.session, Kind: a.kind, By: a.by, Product: a.product, Name: a.name, Folder: a.folder, Only: a.only, Project: a.project, Settings: a.settings, Sandbox: c.sandbox(a.settings), Browser: a.browser, Policy: pending.policy, Role: a.role, Preflight: true, NewRun: func() (string, int64) { return newRun(), 1 }, Report: func(protocol.Runtime) {}}
		c.working.Go(func() {
			defer cancel()
			h := host{c: c, a: a, ctx: ctx}
			err := verifier.Verify(ctx, job, h)
			if err == nil {
				// A newer Save only must never be delivered as a pending older apply.
				current, refreshErr := h.currentPolicy(ctx, false)
				if refreshErr != nil || current == nil || current.Revision != pending.policy.Revision {
					err = errors.New("The saved revision could not be reconfirmed")
				}
			}
			c.mu.Lock()
			defer c.mu.Unlock()
			if a.apply != pending || a.ctx.Err() != nil {
				return
			}
			pending.checking = false
			if err != nil {
				r := *a.runtime
				r.Request, r.Replaces = pending.request, ""
				r.Revision = pending.policy.Revision
				r.State = "failed"
				r.Detail = "The replacement could not be verified; the current session was preserved"
				c.sendFor(a, r)
				a.apply = nil
				return
			}
			if c.applyHeld(a) || a.working || a.left || len(a.helpers) > 0 || len(a.asks) > 0 || len(a.needs) > 0 || a.state != protocol.Running || a.runtime == nil || a.runtime.State == "paused" || a.runtime.Run != pending.run {
				return
			}
			pending.ready = true
			c.applyIfSafe(a)
		})
		return
	}
	a.policy = pending.policy
	a.policyRequest = pending.request
	a.replaces = pending.run
	a.apply = nil
	a.anew = true
	a.back = make(chan struct{})
	if a.end != nil {
		a.end()
	}
}
