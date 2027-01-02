package control

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/link"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
)

// stay keeps the personal connection separate from every product link.
func (c *Control) stay(ctx context.Context) {
	before := ""
	for ctx.Err() == nil {
		drained(c.reload)
		credential, err := c.config.Store.Credential()
		if err != nil {
			c.log("%v", err)
		} else if before != "" && credential != before {
			if c.loggedOut(before) {
				before = ""
				continue
			}
			select {
			case <-ctx.Done():
			case <-c.reload:
			}
			continue
		}
		c.mu.Lock()
		c.legacy = err != nil || credential != ""
		c.mu.Unlock()
		if credential == "" {
			c.Changed(link.Status{State: link.LoggedOut})
		} else {
			server := c.now().Server
			here, unlink := context.WithCancel(ctx)
			searched := c.search(here, server)
			client := link.NewClient(server, credential, c.config.Version)
			line := link.New(client, c, c.out, c.config.Times)
			before = credential
			c.mu.Lock()
			if len(c.reload) > 0 {
				unlink()
			}
			c.link, c.linked, c.unlink = line, credential, unlink
			c.mu.Unlock()
			err := line.Run(here)
			unlink()
			<-searched
			c.mu.Lock()
			c.link = nil
			c.mu.Unlock()
			switch {
			case errors.Is(err, context.Canceled):
				continue
			case errors.Is(err, link.ErrLoggedOut):
				if c.loggedOut(credential) {
					before = ""
					continue
				}
			case errors.Is(err, link.ErrTooOld):
				c.log("Not connected: %v", err)
				c.Changed(link.Status{State: link.TooOld, Why: err.Error()})
			}
		}
		select {
		case <-ctx.Done():
		case <-c.reload:
		}
	}
}

func drained(c <-chan struct{}) {
	select {
	case <-c:
	default:
	}
}

// loggedOut is what happens when CloudReady doesn't take the credential any more, such as after "Disconnect".
func (c *Control) loggedOut(credential string) bool {
	c.Changed(link.Status{State: link.LoggedOut})
	c.mu.Lock()
	c.legacy, c.migrationOffers = false, nil
	waiting := false
	for _, p := range c.productLinks {
		if p.handingOff() && p.upgrade.candidate.MatchesLegacy(credential) {
			waiting = true
			break
		}
	}
	var stopping []*agent
	for _, a := range c.live {
		if a.scope == nil {
			p := c.productLinks[a.product.ID]
			if p == nil || !p.handingOff() || !p.upgrade.candidate.MatchesLegacy(credential) {
				a.stop()
				stopping = append(stopping, a)
			}
		}
	}
	if waiting {
		// The server may retire the last legacy key before the candidate acknowledges the handoff.
		c.mu.Unlock()
		return false
	}
	if now, err := c.config.Store.Credential(); err == nil && now == credential {
		if err := c.config.Store.LogOut(); err != nil {
			c.log("The credential couldn't be deleted: %v", err)
		}
	}
	c.log("This computer isn't logged in any more. Its legacy agents stop")
	c.mu.Unlock()
	for _, a := range stopping {
		<-a.gone
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.saved(c.starts.told(c.starts.untold()...))
	c.lost = slices.DeleteFunc(c.lost, func(one Lost) bool { return !strings.HasPrefix(one.Start, "scope:") })
	c.nothingOpen()
	c.settleLegacyDisconnects()
	c.forgetUnreached()
	c.tell()
	return true
}

// ---- The connection

// Hello says all that counts, and starts the outbox anew with the requests that are still open.
func (c *Control) Hello(version int) protocol.Hello {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.speaks = version
	h := c.helloFor(nil, version)
	c.saidKinds = h.Kinds
	c.told, c.prompted, c.usage = h.Products, h.Prompt, nil
	return h
}

func (c *Control) helloFor(scope *productLink, version int) protocol.Hello {
	h := protocol.Hello{
		Protocol: version, Version: c.config.Version, Name: c.config.Computer, System: c.config.System,
		Permissions: c.settings.Permissions, Sandbox: c.sandbox(c.settings), Agents: []protocol.AgentState{},
		Products: c.productsFor(scope), OthersMay: protocol.OthersMay{PushMain: c.settings.OthersPushMain, Deploy: c.settings.OthersDeploy},
		AgentLimit: c.settings.AgentLimit, Prompt: c.settings.Prompt,
		Computer: c.parts, Websites: len(c.settings.Websites), GraphicsForAgents: c.graphics(c.settings), People: c.settings.May(),
	}
	if scope != nil {
		h.Prompt = ""
		h.People = []protocol.PersonMay{}
		if version < protocol.ProductOnly {
			h.People = scope.people()
		}
		if version < protocol.ProductOnly && scope.record.Approved {
			h.Operator = scope.record.Operator
		}
	}
	h.AgentBrowser = c.config.agentBrowser(c.settings)
	if version >= protocol.Preferences {
		h.PreferredBrowser = string(c.settings.Browser.Preferred)
	}
	h.Kinds = c.catalogKinds(c.toldKinds(), version)
	if scope == nil {
		h.Folder = c.legacyFolder()
	}
	var open []protocol.FromComputer
	if scope != nil && scope.record.Disconnecting {
		open = append(open, protocol.Leave{Product: scope.id()})
	}
	for _, a := range c.live {
		if a.scope != scope && (scope == nil || !scope.handingOff() || !scope.record.Approved || a.scope != nil || a.product.ID != scope.id()) {
			continue
		}
		h.Agents = append(h.Agents, a.told())
		for _, q := range a.asks {
			open = append(open, q.message)
		}
		for _, n := range a.needs {
			if version >= protocol.Needing {
				open = append(open, n.message)
			}
		}
		if version >= protocol.Preferences {
			for _, r := range a.endedRuns {
				open = append(open, r)
			}
			if a.runtime != nil {
				open = append(open, *a.runtime)
			}
			for request := range a.refreshes {
				open = append(open, protocol.Refresh{Start: a.start, Request: request})
			}
		}
		if a.newKey != nil {
			open = append(open, protocol.NewKey{Start: a.start})
		}
	}
	h.Terminals = []string{}
	if scope == nil {
		if c.knowsNeeds() {
			open = append(open, protocol.Blocked{Terminals: c.blocked})
		}
		c.named = hashes(c.movable())
		h.Terminals = c.named
	}
	out, starts := c.connectionState(scope)
	var untold []protocol.AgentState
	switch {
	case scope == nil:
		untold = starts.untoldWhere(func(one start) bool { return !c.activeProduct(one.Product) })
	case scope.handingOff():
		if scope.record.Approved {
			untold = c.starts.untoldWhere(func(one start) bool { return one.Product == scope.id() })
		}
	default:
		untold = starts.untold()
	}
	h.Agents = append(h.Agents, untold[max(0, len(untold)-(mostAgents-len(h.Agents))):]...)
	out.Restart(open...)
	return h
}

// knowsNeeds says whether the CloudReady of this connection knows Needs, Blocked and Choose.
func (c *Control) knowsNeeds() bool { return c.speaks >= protocol.Needing }

// mostAgents is how many can be in a hello.
const mostAgents = 100

// Opened says that CloudReady knows all that was in the hello.
func (c *Control) Opened(h protocol.Hello, as protocol.Connected) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if h.Protocol >= protocol.Sharing {
		c.meet(as)
	} else { // it says nothing about products
		c.nothingOpen()
	}
	if h.Protocol >= protocol.Telling && as.PromptKept {
		c.dropPrompt()
	}
	c.saved(c.starts.told(h.Agents...))
	close(c.back)
	c.back = make(chan struct{})
	c.reconnectAgents(nil)
	// Preserve the connected users shown by permissions during reconnect.
	// Discovery waits for grants confirmed on the new account stream.
	c.awaitingAccountProducts = h.Protocol == protocol.AccountPolicy
	c.wakeMeasurements()
	c.log("Connected to CloudReady")
	c.tellUpdate()
	c.refreshMigrations()
	if !c.knowsNeeds() { // such as after an update of CloudReady was taken back
		for _, a := range c.live {
			if a.scope != nil {
				continue
			}
			for _, n := range a.needs {
				n.cant()
			}
		}
	}
}

// Arrived says that CloudReady knows about this message.
func (c *Control) Arrived(m protocol.FromComputer) {
	if state, ok := m.(protocol.Agent); ok {
		c.mu.Lock()
		defer c.mu.Unlock()
		c.saved(c.starts.told(protocol.AgentState(state)))
	}
}

// Changed says how the connection is.
func (c *Control) Changed(s link.Status) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.status != s {
		c.status = s
		if s.State == link.LoggedOut && !c.legacy {
			c.settleLegacyDisconnects()
		}
		c.tell()
		if s.State == link.Connected { // something can have changed since the hello
			c.tellKinds()
		}
	}
}

// Received does what CloudReady asks for. These are all the things that it can ask.
func (c *Control) Received(m protocol.FromServer) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.received(nil, m)
}

func (c *Control) received(scope *productLink, m protocol.FromServer) {
	switch m := m.(type) {
	case protocol.Products:
		if scope == nil {
			c.has(m.Products)
			c.awaitingAccountProducts = false
			c.discoverAccountsDue(time.Now())
		} else {
			scope.has(m.Products)
			c.discoverDue(c.probeScope(scope, ""), time.Now())
		}
		for _, a := range c.live {
			if a.scope == scope && a.apply != nil {
				c.applyIfSafe(a)
			}
		}
	case protocol.Called:
		if scope == nil {
			c.called = m.Name
		}
		c.tell()
	case protocol.Show:
		if scope == nil && c.config.Show != nil && time.Since(c.shown) > seldom {
			c.shown = time.Now()
			c.config.Show(m.What)
		}
	case protocol.RefreshModels:
		if target := c.probeScope(scope, m.Product); c.canProbe(target) {
			for _, id := range m.Agents {
				c.discoverOne(target, id, m.Request, time.Now())
			}
		}
	case protocol.ValidateChoice:
		if target := c.probeScope(scope, m.Product); c.canProbe(target) {
			c.validateChoice(target, m)
		}
	case protocol.Inspect:
		c.inspectPolicy(scope, m)
	case protocol.Apply:
		c.applyPolicy(scope, m)
	case protocol.Refreshed:
		if a := c.findOn(scope, m.Start); a != nil && a.refreshes[m.Request] != nil {
			select {
			case a.refreshes[m.Request] <- m.Policy:
			default:
			}
		}
	case protocol.Start:
		c.begin(scope, m)
	case protocol.Stop:
		c.end(scope, m.Start)
	case protocol.Interrupt:
		if a := c.findOn(scope, m.Start); a != nil {
			signal(a.interrupted)
		}
	case protocol.Notify:
		if a := c.findOn(scope, m.Start); a != nil {
			signal(a.notified)
		}
	case protocol.End:
		if scope == nil {
			c.endTerminal(m.Start)
		}
	case protocol.Answer:
		c.answer(scope, m)
	case protocol.Choose:
		c.choose(scope, m)
	case protocol.Key:
		c.key(scope, m)
	case protocol.Name:
		if a := c.findOn(scope, m.Start); a != nil && a.by == "" {
			a.name = m.Name
			c.tell()
		}
	}
}

// connectionState returns the outbox and durable start records that belong to one connection.
func (c *Control) connectionState(scope *productLink) (*link.Outbox, *memory) {
	if scope != nil {
		return scope.out, scope.starts
	}
	return c.out, c.starts
}

func (c *Control) sendFor(a *agent, m protocol.FromComputer) {
	out, _ := c.connectionState(a.scope)
	out.Put(m)
}

func (c *Control) saveFor(a *agent, state protocol.AgentState) {
	_, starts := c.connectionState(a.scope)
	c.saved(starts.set(a.product.ID, state))
}

func (c *Control) connectedFor(a *agent) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if a.scope != nil {
		return a.scope.status.State == link.Connected
	}
	return c.status.State == link.Connected
}

func (c *Control) speaksFor(a *agent) int {
	if a.scope != nil {
		return a.scope.version
	}
	return c.speaks
}

func (c *Control) reconnectAgents(scope *productLink) {
	for _, back := range c.endedBack[scope] {
		close(back)
	}
	delete(c.endedBack, scope)
	for _, a := range c.live {
		if a.scope == scope {
			close(a.reconnected)
			a.reconnected = make(chan struct{})
			a.watchedReconnect = false
		}
	}
}
