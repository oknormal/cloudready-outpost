package control

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/link"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

// The agents that this computer has, such as Claude Code. Which ones, and what each may, is in a file of its own: see settings.Kind. How each is doing is only
// known while Outpost runs: from the last look, and from what an agent of it said last.

const (
	// looks is how often Outpost looks for the program and the login of each, and looksAgain how often while one of them isn't ready.
	looks      = 5 * time.Minute
	looksAgain = time.Minute
	// limits is how long one counts as at its limit that doesn't say when that is over, unless one of its agents still waits for that.
	limits = time.Hour
)

// doing is how one of them is. The zero value is ready.
type doing struct {
	state protocol.KindState
	// until is when the limit is over, and known says that the agent said so.
	until time.Time
	known bool
	// mark is what the agent looked like when a test said so, see there. It is empty when something else did.
	mark string
}

// stateOf is the state at this moment. A limit ends by itself, but not while an agent waits for its end: that one tries again and again.
func (c *Control) stateOf(kind string) protocol.KindState {
	d := c.doing[kind]
	if d.state == protocol.AtLimit && !time.Now().Before(d.until) && !slices.ContainsFunc(c.live, func(a *agent) bool {
		return a.kind.ID == kind && slices.ContainsFunc(a.needs, func(n *need) bool { return n.message.Kind == protocol.UsageLimit })
	}) {
		return protocol.Ready
	}
	return cmp.Or(d.state, protocol.Ready)
}

// readKinds takes the list from the file. When that is broken, no agent starts, as with the settings.
func (c *Control) readKinds() error {
	all, err := c.config.Store.Kinds()
	if err != nil {
		return err
	}
	c.kinds = all
	return nil
}

// toldKinds are those that CloudReady hears about.
func (c *Control) toldKinds() []protocol.Kind {
	list := []protocol.Kind{}
	for _, k := range c.kinds {
		if !k.On {
			continue
		}
		d := c.doing[k.ID]
		one := k.Told(c.stateOf(k.ID))
		one.Version = cmp.Or(c.versions[k.ID], one.Version)
		if one.State == protocol.AtLimit && d.known && time.Now().Before(d.until) {
			one.Resets = moment(d.until)
		}
		list = append(list, one)
	}
	return list
}

// moment writes a time as CloudReady reads it.
func moment(at time.Time) string { return at.UTC().Format("2006-01-02T15:04:05Z") }

// tellKinds tells CloudReady about them when something is different.
func (c *Control) tellKinds() {
	now := c.toldKinds()
	for _, p := range c.productLinks {
		p.tellKinds(now)
	}
	now = c.catalogKinds(now, c.speaks)
	c.discoverAccountsDue(time.Now())
	if slices.Equal(now, c.saidKinds) {
		return
	}
	c.tell()
	if c.speaks < protocol.Naming || c.status.State != link.Connected { // the next hello has them
		return
	}
	c.saidKinds = now
	c.out.Put(protocol.Kinds{Kinds: now})
}

// is remembers how one is doing.
func (c *Control) is(kind string, d doing) {
	if c.doing[kind] == d {
		return
	}
	c.doing[kind] = d
	c.tellKinds()
}

// came is what the end of one agent says about all of its kind. A crash says nothing: the next one can be fine.
func (c *Control) came(a *agent, failure *agents.Failure) {
	switch failure.Reason {
	case protocol.NotLoggedIn:
		c.is(a.kind.ID, doing{state: protocol.NeedsLogin, mark: mark(a.kind)})
		worked := a.kind.Tested != nil || a.kind.Way == settings.WayOwn
		if _, has := c.late[a.kind.ID]; !has && worked && time.Since(c.began) < 10*time.Minute {
			if c.late == nil {
				c.late = map[string]int{}
			}
			c.late[a.kind.ID] = 0
		}
	case protocol.NotInstalled, protocol.Outdated:
		c.is(a.kind.ID, doing{state: protocol.CantStart})
	case protocol.Limit:
		c.limited(a.kind.ID, time.Time{})
	}
}

// limited says that one is at its limit, until then or for a while.
func (c *Control) limited(kind string, resets time.Time) {
	d := doing{state: protocol.AtLimit, until: resets, known: true}
	if resets.IsZero() {
		d.until, d.known = time.Now().Add(limits), false
	}
	c.is(kind, d)
}

// look looks for the program and the login of each that is on, again and again until ctx ends, and when something about them changed.
func (c *Control) look(ctx context.Context) {
	if c.config.Look == nil && c.config.Find == nil {
		return
	}
	for ctx.Err() == nil {
		c.mu.Lock()
		all := slices.Clone(c.kinds)
		c.mu.Unlock()
		c.finding()
		ready := true
		for _, k := range all {
			if k.On && c.config.Look != nil && !c.looksAt(ctx, k) {
				ready = false
			}
		}
		next := looks
		if !ready {
			next = looksAgain
		}
		select {
		case <-ctx.Done():
		case <-time.After(next):
		case <-c.relook:
		}
	}
}

// looksAt looks at one, and says whether it is ready. It starts none: see Config.Look.
func (c *Control) looksAt(ctx context.Context, k settings.Kind) bool {
	version, err := c.config.Look(ctx, k)
	c.mu.Lock()
	defer c.mu.Unlock()
	if ctx.Err() != nil {
		return false
	}
	if version != "" && c.versions[k.ID] != version {
		c.versions[k.ID] = version
		c.tellKinds()
	}
	var failure *agents.Failure
	was, before := c.stateOf(k.ID), c.doing[k.ID].mark
	switch {
	case errors.As(err, &failure) && failure.Reason == protocol.NotLoggedIn:
		c.is(k.ID, doing{state: protocol.NeedsLogin})
	case err != nil:
		c.is(k.ID, doing{state: protocol.CantStart})
	case was == protocol.AtLimit:
	case before != "" && before == mark(k): // this look can't see it. A turn or a test says it, or somebody logged in or updated it
		c.looksLater(k)
	default:
		c.is(k.ID, doing{})
	}
	now := c.stateOf(k.ID)
	if err != nil && was != now {
		c.log("%s isn't ready: %v", k.Name, err)
	} else if was != now {
		c.log("%s is %s now", k.Name, now)
	}
	c.tellKinds() // a limit can be over
	return now == protocol.Ready
}

// later is when looksLater does that, from the start of Outpost on. The last time is for agents that do without a keyring for an hour after it was closed once.
var later = []time.Duration{time.Minute, 5 * time.Minute, 15 * time.Minute, 30 * time.Minute, 70 * time.Minute}

// looksLater starts an agent that couldn't read its login right after Outpost started, to see whether it can now: a keyring is closed until somebody types their
// password. It does that only a few times, because some agents open a page to log in.
func (c *Control) looksLater(k settings.Kind) {
	n, late := c.late[k.ID]
	d, can := c.config.Runner.(agents.Discoverer)
	if !late || !can || n == len(later) || time.Since(c.began) < later[n] {
		return
	}
	c.late[k.ID]++
	c.probe(k, false, true, func(ctx context.Context, job agents.Job, h probeHost) func(bool) {
		err := ctx.Err()
		if err == nil {
			_, err = d.Discover(ctx, job, h)
		}
		return func(current bool) {
			if err == nil && current {
				c.log("%s can read its login now", k.Name)
				c.is(k.ID, doing{})
			}
		}
	})
}

// kindFor is the agent that a Start is about, or why it can't be that one. `by` is whose it is, when that is someone else.
func (c *Control) kindFor(id, by, whose string) (settings.Kind, *agents.Failure) {
	return c.kindWith(id, by, c.settingsFor(nil, by, whose))
}

func (c *Control) kindWith(id, by string, s settings.Settings) (settings.Kind, *agents.Failure) {
	k := settings.KindOf(c.kinds, id)
	if k == nil || !k.On {
		// Failed starts still need a nonempty wire identity. "default" names
		// the unresolved request, not an installed provider. It is never routed.
		none := settings.Kind{ID: cmp.Or(id, "default")}
		if k != nil {
			none = *k
		}
		if id == "" {
			return none, &agents.Failure{Reason: protocol.NoAgent, Err: errors.New("no default agent is enabled; choose an agent in Outpost or run outpost agents on NAME")}
		}
		return none, &agents.Failure{Reason: protocol.NoAgent, Err: fmt.Errorf("the agent %q isn't turned on here", id)}
	}
	if _, stale := c.stale(*k, c.sandbox(s)); stale { // it is tested first, see ready
		return *k, agents.Keeps(asking(*k), s, c.sandbox(s), by)
	}
	return *k, agents.Keeps(*k, s, c.sandbox(s), by)
}

// told is what CloudReady hears about an agent while it is here.
func (a *agent) told() protocol.AgentState {
	return protocol.AgentState{Start: a.start, State: a.state, Agent: a.kind.ID}
}

// holds says why an agent of someone else can't go on, when something was taken away from them. What it can change is settled at the start for all that Outpost has
// no code for.
func (c *Control) holds(a *agent) error {
	if a.state == protocol.Waiting { // it is looked at again when it is approved
		return nil
	}
	return c.holdsAs(a, a.kind, a.settings)
}

// holdsAs is holds for one that started with these settings.
func (c *Control) holdsAs(a *agent, kind settings.Kind, from settings.Settings) error {
	k := settings.KindOf(c.kinds, kind.ID)
	if k == nil || !k.On {
		return fmt.Errorf("%s isn't turned on here any more", kind.Name)
	}
	may := c.may(a)
	if kind.Way != settings.WayOwn && may.Permissions.Edit != from.Permissions.Edit {
		return fmt.Errorf("%s keeps what it could change at its start", kind.Name)
	}
	if may.Permissions.Deploy != protocol.Never && slices.ContainsFunc(from.Logins, func(login string) bool { return !slices.Contains(c.settings.Logins, login) }) {
		return errors.New("a login that it has for deploying was closed")
	}
	if failure := agents.Keeps(kind, may, c.sandbox(may), a.by); failure != nil {
		return failure
	}
	return nil
}
