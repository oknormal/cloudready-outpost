package control

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/link"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

// productLink owns the wire state of one binding. All fields except its immutable controller, record identity,
// and outbox are accessed under the controller lock. Replacing the pointer fences callbacks from old links.
type productLink struct {
	catalog     *catalogScope
	control     *Control
	record      settings.ProductBinding
	transport   *productTransport
	upgrade     *migrationRun
	line        *link.Link
	out         *link.Outbox
	starts      *memory
	version     int
	status      link.Status
	back        chan struct{}
	runner      string
	called      string
	wanted      *protocol.ForProduct
	told        []protocol.ToldProduct
	kinds       []protocol.Kind
	accessError string
	usage       *protocol.Usage
	usageAt     time.Time
}

// productTransport is the renewable connection for a binding. Agents keep the binding when its transport is replaced.
type productTransport struct {
	binding *productLink
	record  settings.ProductConnection
	cancel  context.CancelFunc
	line    *link.Link
	done    chan struct{}
	staged  *settings.PairingCandidate
	failed  bool
}

func (t *productTransport) current() bool {
	return t.binding.current() && t.binding.transport == t && !t.failed
}

func (p *productLink) id() string { return p.record.Product.ID }

func (p *productLink) current() bool {
	return p.control.productLinks[p.id()] == p && p.record.Credential != ""
}

// syncProductLinks reconciles the credential store without restarting unaffected connections. The controller lock is held.
func (c *Control) syncProductLinks() {
	if c.online == nil || c.ending {
		return
	}
	records, err := c.config.Store.ProductBindings()
	c.productBroken = err
	seen := map[string]bool{}
	for _, binding := range records {
		id := binding.Product.ID
		seen[id] = true
		p := c.productLinks[id]
		if p != nil && p.record.ProductConnection == binding.ProductConnection {
			p.record.Approved, p.record.Operator, p.record.Disconnecting = binding.Approved, binding.Operator, binding.Disconnecting
			if p.transport != nil && p.transport.failed && binding.Credential != "" {
				p.connect(c.online, nil)
			}
			continue
		}
		if p != nil && p.record.Server == binding.Server && p.record.Computer == binding.Computer &&
			p.record.Credential != "" && binding.Credential != "" {
			p.record = binding
			if p.transport == nil || p.transport.record.Credential != binding.Credential || p.transport.failed {
				p.connect(c.online, nil)
			}
			continue
		}
		if p != nil {
			c.dropProductLink(p)
		}
		p = &productLink{control: c, record: binding, status: link.Status{State: link.LoggedOut}, back: make(chan struct{})}
		c.productLinks[id] = p
		if binding.Credential == "" {
			continue
		}
		p.starts, err = recall(c.config.Store.ProductStarts(binding.ProductConnection))
		if err != nil {
			c.log("The list of starts for %s was broken: %v", binding.Product.Name, err)
		}
		p.out = link.NewOutbox()
		p.connect(c.online, nil)
	}
	for id, p := range c.productLinks {
		if !seen[id] && p.upgrade == nil {
			c.dropProductLink(p)
		}
	}
}

func (p *productLink) connect(online context.Context, staged *settings.PairingCandidate) {
	c := p.control
	previous := p.transport
	if previous != nil {
		previous.cancel()
	}
	ctx, cancel := context.WithCancel(online)
	t := &productTransport{binding: p, record: p.record.ProductConnection, cancel: cancel, done: make(chan struct{}), staged: staged}
	if staged != nil {
		t.record = staged.ProductConnection
	}
	client := link.NewClient(t.record.Server, t.record.Credential, c.config.Version)
	if !t.record.ProductOnly {
		client.LegacyProduct()
	}
	t.line = link.New(client, t, p.out, c.config.Times)
	p.transport, p.line, p.status, p.wanted = t, t.line, link.Status{State: link.Connecting}, nil
	c.productWork.Go(func() {
		defer close(t.done)
		if previous != nil {
			<-previous.done
		}
		if ctx.Err() == nil {
			t.run(ctx)
		}
	})
}

func (t *productTransport) run(ctx context.Context) {
	err := t.line.Run(ctx)
	p := t.binding
	c := p.control
	if errors.Is(err, link.ErrLoggedOut) {
		c.mu.Lock()
		defer c.mu.Unlock()
		c.syncProductLinks()
		if t.current() {
			if p.upgrade != nil {
				p.abortMigration(errors.New("CloudReady refused the upgrade candidate. Retry this product’s upgrade while the account connection is online."))
				c.forgetUnreached()
			} else {
				t.retire(t.staged == nil)
			}
		}
	} else if errors.Is(err, link.ErrUnready) {
		c.mu.Lock()
		defer c.mu.Unlock()
		if t.current() && p.upgrade != nil {
			p.abortMigration(err)
		}
	} else if errors.Is(err, link.ErrTooOld) {
		t.Changed(link.Status{State: link.TooOld, Why: err.Error()})
	}
}

// retire applies the server's authenticated acknowledgement under the controller lock.
func (t *productTransport) retire(recoverRotation bool) {
	p := t.binding
	c := p.control
	candidate, retired, err := c.config.Store.RejectProductKey(p.record.ProductConnection, recoverRotation)
	if candidate != nil && !c.ending {
		p.connect(c.online, candidate)
	} else if retired || err != nil {
		if retired && p.record.Disconnecting {
			c.clearMigrationLeave(p.id())
		}
		p.status, p.wanted = link.Status{State: link.LoggedOut}, nil
		p.record.Approved, p.record.Operator = false, ""
		c.stopConnectionAgents(p)
		if retired {
			c.log("%s isn't connected to this computer any more", t.record.Product.Name)
		}
		if retired && !(c.legacy && c.accountMayHave(p.id())) {
			c.forget([]string{p.id()}, false) // says itself in the log what went wrong, and then the next start deletes what is left
		}
		if err != nil {
			p.accessError = "CloudReady rejected the key, but Outpost could not clear it from this computer."
			c.log("The credential for %s couldn't be deleted: %v", t.record.Product.Name, err)
		}
	}
	c.syncProductLinks()
	c.tell()
}

func (p *productLink) sendLeave() {
	if p.record.Disconnecting && p.out != nil {
		p.out.Put(protocol.Leave{Product: p.id()})
	}
}

func (c *Control) dropProductLink(p *productLink) {
	delete(c.productLinks, p.id())
	delete(c.endedBack, p)
	if p.transport != nil {
		p.transport.cancel()
	}
	c.stopConnectionAgents(p)
}

func (c *Control) stopConnectionAgents(p *productLink) (live []*agent) {
	for _, a := range c.live {
		if a.scope == p {
			a.stop()
			live = append(live, a)
		}
	}
	return live
}

// Every connection receives only its own unfinished messages before Outpost shuts down.
func (c *Control) drainConnections(ctx context.Context) {
	c.mu.Lock()
	var all []*link.Outbox
	if c.status.State == link.Connected {
		all = append(all, c.out)
	}
	for _, p := range c.productLinks {
		if p.status.State == link.Connected {
			all = append(all, p.out)
		}
	}
	c.mu.Unlock()
	last, done := context.WithTimeout(ctx, goodbye)
	defer done()
	var draining sync.WaitGroup
	for _, out := range all {
		draining.Go(func() { out.Empty(last) })
	}
	draining.Wait()
}

func (t *productTransport) Hello(version int) protocol.Hello {
	p := t.binding
	c := p.control
	c.mu.Lock()
	defer c.mu.Unlock()
	if !t.current() {
		return protocol.Hello{}
	}
	if p.upgrade != nil {
		c.read()
		if !slices.Contains(c.settings.Leaving, p.id()) {
			folder, err := c.upgradeFolder(p.id())
			if err == nil && folder != p.upgrade.candidate.Folder {
				err = errors.New("the product folder changed before the upgrade")
			}
			if err != nil {
				p.abortMigration(err)
				return protocol.Hello{}
			}
		}
		candidate, err := c.config.Store.RefreshProductMigration(p.upgrade.candidate)
		if err != nil {
			p.abortMigration(err)
			return protocol.Hello{}
		}
		p.upgrade.candidate, p.record.Approved = candidate, candidate.Approved
		p.upgrade.started = true
	}
	h := c.helloFor(p, version)
	p.told, p.kinds, p.usage = h.Products, h.Kinds, nil
	return h
}

func (t *productTransport) Opened(hello protocol.Hello, as protocol.Connected) {
	p := t.binding
	c := p.control
	c.mu.Lock()
	defer c.mu.Unlock()
	if !t.current() {
		return
	}
	if t.staged != nil {
		if err := t.confirmRecoveredKey(); err != nil {
			p.accessError = "CloudReady accepted the replacement key, but Outpost could not save it."
			c.log("The replacement key for %s couldn't be saved: %v", t.record.Product.Name, err)
			t.failed = true
			t.cancel()
			c.tell()
			return
		}
		t.staged = nil
	}
	p.runner, p.called, p.version = as.Runner, as.Name, hello.Protocol
	if p.upgrade != nil {
		if err := p.adoptMigration(hello); err != nil {
			t.failed = true
			p.accessError = err.Error()
			t.cancel()
			c.tell()
			return
		}
	}
	if p.record.Disconnecting {
		c.clearMigrationLeave(p.id())
	}
	p.wanted = nil // wait for the new stream's current grants before accepting delegated approvals
	c.saved(p.starts.told(hello.Agents...))
	close(p.back)
	p.back = make(chan struct{})
	c.reconnectAgents(p)
	c.wakeMeasurements()
	p.tellUpdate()
	p.tellProducts()
	c.log("Connected to %s", p.record.Product.Name)
}

func (t *productTransport) confirmRecoveredKey() error {
	p := t.binding
	store := p.control.config.Store
	unlock, err := store.LockProductConnections()
	if err != nil {
		return err
	}
	defer unlock()
	confirmed, err := store.PromoteProductConnection(*t.staged, protocol.PairedAs{
		Product: t.record.Product, Computer: t.record.Computer,
	})
	if err != nil {
		return err
	}
	p.record = confirmed
	p.control.log("Recovered the replacement key for %s", confirmed.Product.Name)
	return nil
}

func (t *productTransport) Arrived(m protocol.FromComputer) {
	p := t.binding
	c := p.control
	c.mu.Lock()
	defer c.mu.Unlock()
	if !t.current() {
		return
	}
	switch m := m.(type) {
	case protocol.Agent:
		c.saved(p.starts.told(protocol.AgentState(m)))
	case protocol.Leave:
		if p.record.Disconnecting && m.Product == p.id() {
			t.retire(false)
			t.cancel()
		}
	}
}

func (t *productTransport) Received(m protocol.FromServer) {
	p := t.binding
	c := p.control
	c.mu.Lock()
	defer c.mu.Unlock()
	if t.current() {
		c.received(p, m)
	}
}

func (t *productTransport) Changed(status link.Status) {
	p := t.binding
	c := p.control
	c.mu.Lock()
	defer c.mu.Unlock()
	if t.current() && p.status != status {
		p.status = status
		if status.State == link.Connected {
			p.tellProducts()
			p.tellKinds(c.toldKinds())
		}
		c.tell()
	}
}

func (t *productTransport) Log(format string, values ...any) {
	t.binding.control.log("%s: "+format, append([]any{t.record.Product.Name}, values...)...)
}

func (p *productLink) tellProducts() {
	now := p.control.productsFor(p)
	if p.status.State == link.Connected && !slices.Equal(now, p.told) {
		p.told = now
		p.out.Put(protocol.ProductsHere{Products: now})
	}
}

func (p *productLink) tellKinds(now []protocol.Kind) {
	now = p.control.catalogKinds(now, p.version)
	if p.status.State == link.Connected && !slices.Equal(now, p.kinds) {
		p.kinds = now
		p.out.Put(protocol.Kinds{Kinds: now})
		p.control.discoverDue(p.control.probeScope(p, ""), time.Now())
	}
}
