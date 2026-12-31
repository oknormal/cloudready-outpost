package control

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/known"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

// One agent can have another one of this computer do something. That one, the helper, has the sandbox, the permissions and the folder of the one that asks, and
// never more. Its questions come up in the same chat, with its name. It has no chat and no key of CloudReady, asks no other agent, and ends with the one that
// asked. CloudReady hears of it only when it asks for something.

// helper is one that is at work.
type helper struct {
	kind    settings.Kind
	stop    context.CancelFunc
	runtime *protocol.Runtime
	catalog []agents.ModelInfo
	role    protocol.Role
	refine  *protocol.RoleChoice
	apply   *policyApply
}

// count is how many agents run here, with those that help.
func (c *Control) count() int {
	n := len(c.live)
	for _, a := range c.live {
		n += len(a.helpers)
	}
	return n
}

// Helpers are all that are on, whatever they are doing right now: an agent reads this once, at its start.
func (h host) Helpers() (all []settings.Kind) {
	if _, ok := h.c.config.Runner.(agents.Helping); !ok {
		return nil
	}
	h.c.mu.Lock()
	defer h.c.mu.Unlock()
	for _, k := range h.c.kinds {
		if _, cant := h.c.helperOf(h.a, k.ID); cant == nil {
			all = append(all, k)
		}
	}
	return all
}

// helperOf is the agent with this id, when it can help that one.
func (c *Control) helperOf(a *agent, id string) (settings.Kind, *agents.Failure) {
	if id == a.kind.ID && a.policy == nil {
		return a.kind, &agents.Failure{Reason: protocol.NoAgent, Err: errors.New("it is the same agent")}
	}
	return c.kindWith(id, a.by, c.may(a))
}

var errNoManagedTools = errors.New("needs verified CloudReady tool access for delegated work. Test it in Outpost or choose another agent")

// Help has another agent do something, and gives what it said at the end. The error is for the agent that asks.
func (h host) Help(ctx context.Context, id, prompt, folder string) (string, error) {
	return h.HelpWith(ctx, agents.HelpRequest{Agent: id, Prompt: prompt, Folder: folder})
}
func (h host) HelpWith(ctx context.Context, req agents.HelpRequest) (string, error) {
	id, prompt, folder := req.Agent, req.Prompt, req.Folder
	if req.Model != "" || req.Effort != "" {
		return "", errors.New("Model and effort overrides require authorized user input; delegate by saved role")
	}
	refinement := protocol.RoleChoice{Effort: req.Effort}
	if req.Model != "" {
		refinement.Model = &protocol.ModelChoice{ID: req.Model}
	}
	if err := refinement.CheckOverride(); err != nil {
		return "", err
	}
	if req.Role == "" {
		req.Role = protocol.PlanningRole
	}
	if req.Role != protocol.PlanningRole && req.Role != protocol.ExecutionRole {
		return "", errors.New("A helper role must be planning or execution")
	}

	runner, ok := h.c.config.Runner.(agents.Helping)
	if !ok {
		return "", errors.New("this Outpost can't do that")
	}
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	defer context.AfterFunc(h.ctx, stop)()
	c := h.c
	c.mu.Lock()
	if h.ctx.Err() != nil {
		c.mu.Unlock()
		return "", h.ctx.Err()
	}
	kind, cant := c.helperOf(h.a, id)
	if cant == nil && c.stateOf(id) == protocol.AtLimit {
		cant = &agents.Failure{Reason: protocol.Limit}
	}
	if cant == nil && c.count() >= c.settings.AgentLimit {
		cant = &agents.Failure{Reason: protocol.TooMany}
	}
	if cant != nil {
		c.log("%s can't have help of %q: %v", h.a.called(), id, cant)
		controlled := h.a.policy != nil
		c.mu.Unlock()
		if controlled {
			return "", fmt.Errorf("Delegation is unavailable: %v. Report the blocker; do not substitute another role or do the delegated work yourself", cant)
		}
		return "", sorry(kind.Name, id, cant)
	}
	one := &helper{kind: kind, stop: stop, role: req.Role}
	if req.Model != "" || req.Effort != "" {
		one.refine = &protocol.RoleChoice{Effort: req.Effort}
		if req.Model != "" {
			one.refine.Model = &protocol.ModelChoice{ID: req.Model}
		}
	}
	if h.a.policy != nil && req.Parent == "" && h.a.runtime != nil {
		req.Parent = h.a.runtime.Run
	}
	h.a.helpers = append(h.a.helpers, one)
	c.log("%s has %s do something, in %s", h.a.called(), kind.Name, settings.Show(folder))
	c.tell()
	// As the one that asks, with what counts for that right now
	as := &agent{kind: kind, by: h.a.by, whose: h.a.whose, settings: c.may(h.a)}
	c.mu.Unlock()
	failed := false
	defer func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		h.a.helpers = slices.DeleteFunc(h.a.helpers, func(other *helper) bool { return other == one })
		if one.runtime != nil {
			m := finishedHelper(*one.runtime, failed)
			if one.apply != nil {
				m.Request = one.apply.request
				m.Revision = one.apply.policy.Revision
			}
			if h.a.endedRuns == nil {
				h.a.endedRuns = map[string]protocol.Runtime{}
			}
			if len(h.a.endedRuns) < 64 {
				h.a.endedRuns[m.Run] = m
			}
			c.sendFor(h.a, m)
		}
		c.tell()
		c.applyIfSafe(h.a)
	}()
	said, err := h.help(ctx, runner, as, prompt, folder, one, req)
	failed = err != nil && ctx.Err() == nil
	if ctx.Err() != nil {
		c.log("%s was stopped, which did something for %s", kind.Name, h.a.who())
		return "", errors.New(kind.Name + " was stopped before it was done")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err == nil {
		c.is(kind.ID, doing{})
		c.log("%s is done with what it did for %s", kind.Name, h.a.who())
		if one.runtime != nil {
			said = "Verified child run: " + one.runtime.Run + "\n\n" + said
		}
		return said, nil
	}
	c.log("%s couldn't do something for %s: %v", kind.Name, h.a.who(), err)
	var failure *agents.Failure
	if errors.As(err, &failure) {
		c.came(as, failure)
	} else {
		failure = &agents.Failure{Reason: protocol.Other, Err: err}
	}
	if h.a.policy != nil {
		return "", fmt.Errorf("Delegated work failed: %v. Report the blocker; do not substitute another role or do the delegated work yourself", failure)
	}
	if errors.Is(err, errNoManagedTools) {
		return "", err
	}
	return "", sorry(kind.Name, id, failure)
}

func (h host) help(ctx context.Context, runner agents.Helping, as *agent, prompt, folder string, one *helper, req agents.HelpRequest) (string, error) {
	c := h.c
	if err := c.ready(ctx, as); err != nil {
		return "", err
	}
	c.mu.Lock()
	job := agents.Job{Start: h.a.start, Kind: as.kind, By: h.a.by, Product: h.a.product, Folder: h.a.folder, Only: h.a.only, Project: folder, Settings: as.settings, Sandbox: c.sandbox(as.settings),
		Browser: h.a.browser, Protect: known.Runs(c.kinds), Helps: h.a.kind.Name,
		Policy: h.a.policy, Role: one.role, Parent: req.Parent, Refine: one.refine,
		NewRun:  func() (string, int64) { return newRun(), 1 },
		Refresh: h.refreshPolicy,
		Models: func(models []agents.ModelInfo) {
			c.mu.Lock()
			defer c.mu.Unlock()
			if ctx.Err() == nil {
				one.catalog = models
			}
		},
		Report: func(m protocol.Runtime) {
			c.mu.Lock()
			defer c.mu.Unlock()
			if ctx.Err() != nil || c.speaksFor(h.a) < protocol.Preferences {
				return
			}
			m.Start = h.a.start
			one.runtime = &m
			c.sendFor(h.a, m)
			if m.State == "verified" && req.Verified != nil {
				req.Verified(m.Run)
			}
		},
	}
	if req.Bridge != nil {
		if job.Kind.Way == settings.WayReplies || job.Kind.Can.Tools != protocol.Does {
			c.mu.Unlock()
			return "", fmt.Errorf("%s %w", job.Kind.Name, errNoManagedTools)
		}
		job.DelegateTools = req.Bridge
		job.Tools = req.Bridge(func() string {
			c.mu.Lock()
			defer c.mu.Unlock()
			if one.runtime != nil && one.runtime.State == "verified" {
				return one.runtime.Run
			}
			return ""
		})
	}
	job.Settings.Prompt = h.a.prompt
	c.mu.Unlock()
	job = c.config.withLogins(job, as.kind.Name, c.log)
	return runner.Help(ctx, job, helperHost{host{c, h.a, ctx, as.kind}}, prompt)
}

// sorry is why nothing came of it, for the agent that asked.
func sorry(name, id string, failure *agents.Failure) error {
	if name == "" {
		name = fmt.Sprintf("%q", id)
	}
	if failure.PolicyConflict && failure.Err != nil {
		return fmt.Errorf("%s cannot start: %s Choose a compatible agent for this role.", name, failure.Err.Error())
	}

	why := ""
	switch failure.Reason {
	case protocol.NoAgent:
		return fmt.Errorf("%s can't help you here: it isn't turned on for you, or it is what you are yourself. Do it yourself, and say so in the chat when somebody wanted that agent", name)
	case protocol.CantKeep:
		why = fmt.Sprintf("can't be held to what is chosen for %q on this computer, so it doesn't start", failure.Permission)
	case protocol.Limit:
		why = "is at its usage limit"
	case protocol.NotLoggedIn:
		why = "isn't logged in on this computer"
	case protocol.TooMany:
		why = "can't start, because as many agents run on this computer as it allows"
	case protocol.NotInstalled, protocol.Outdated:
		why = "can't start on this computer any more"
	default:
		why = "couldn't do it"
		var said *agents.Said
		if errors.As(failure.Err, &said) {
			why += ". It said: " + protocol.OneLine(said.Text, protocol.MaxSays)
		}
	}
	return fmt.Errorf("%s %s. Do it yourself, and say in the chat that it wasn't %s", name, strings.TrimSuffix(why, "."), name)
}

// helperHost is the agents.Host of a helper: that of the agent that asked, without what is about its chat and its life.
type helperHost struct{ host }

func (h helperHost) Helpers() []settings.Kind {
	h.c.mu.Lock()
	controlled := h.a.policy != nil
	h.c.mu.Unlock()
	if controlled {
		return h.host.Helpers()
	}
	return nil
}
func (h helperHost) Help(ctx context.Context, id, prompt, folder string) (string, error) {
	h.c.mu.Lock()
	controlled := h.a.policy != nil
	h.c.mu.Unlock()
	if controlled {
		return h.host.Help(ctx, id, prompt, folder)
	}
	return "", errors.New("a helper asks no other agent")
}
func (h helperHost) Log(format string, values ...any) {
	h.host.Log("%s: %s", h.as.Name, fmt.Sprintf(format, values...))
}
func (h helperHost) Running(string)                                          {}
func (h helperHost) Working(bool)                                            {}
func (h helperHost) Left(bool)                                               {}
func (h helperHost) Wake()                                                   {}
func (h helperHost) Page(func() error)                                       {}
func (h helperHost) Project(string) error                                    { return nil } // it is never where the next agent starts
func (h helperHost) Needs(protocol.Need, time.Time, ...string) (over func()) { return func() {} }
func (h helperHost) Choose(context.Context) (protocol.Choice, error)         { return "", agents.ErrCantAsk }
func (h helperHost) NewKey(context.Context) (string, error) {
	return "", errors.New("a helper has no chat")
}
func (h helperHost) Reconnected() <-chan struct{} { return nil }
func (h helperHost) Interrupted() <-chan struct{} { return nil }
func (h helperHost) Notified() <-chan struct{}    { return nil }

func finishedHelper(m protocol.Runtime, failed bool) protocol.Runtime {
	switch m.State {
	case "verified", "waiting", "paused":
		if failed {
			m.State = "failed"
			m.Detail = "The delegated work failed"
		} else {
			m.State = "ended"
			m.Detail = "The delegated agent ended"
		}
	}
	return m
}
