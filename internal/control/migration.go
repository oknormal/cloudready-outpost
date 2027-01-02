package control

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/link"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

type ProductUpgrade struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Ready bool   `json:"ready"`
	Why   string `json:"why,omitempty"`
}

type migrationRun struct {
	candidate settings.MigrationCandidate
	held      []protocol.Start
	started   bool
	failed    bool
}

func (m *migrationRun) hold(start protocol.Start) {
	if i := slices.IndexFunc(m.held, func(one protocol.Start) bool { return one.Start == start.Start }); i >= 0 {
		m.held[i] = start
	} else if len(m.held) < mostAgents {
		m.held = append(m.held, start)
	}
}

func (p *productLink) handingOff() bool {
	return p.upgrade != nil && p.upgrade.started && !p.upgrade.failed
}

// upgradingProduct covers the claim in flight as well as the candidate that can still be promoted.
func (c *Control) upgradingProduct(id string) bool {
	p := c.productLinks[id]
	return c.pairing.upgrade != nil && c.pairing.busy && c.pairing.product.ID == id ||
		p != nil && p.upgrade != nil && !p.upgrade.failed
}

// RefreshMigrations fetches the authoritative list for the current account connection.
func (c *Control) RefreshMigrations() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.refreshMigrations()
}

func (c *Control) refreshMigrations() {
	if c.ending || c.migrationLoading || !c.legacy || c.linked == "" {
		return
	}
	origin, credential := c.settings.Server, c.linked
	c.migrationLoading = true
	c.working.Go(func() {
		found, err := link.NewClient(origin, credential, c.config.Version).MigrationProducts(c.life)
		c.mu.Lock()
		defer c.mu.Unlock()
		c.migrationLoading = false
		if c.linked == credential && c.legacy {
			c.migrationOffers = found.Products
			if err != nil && !errors.Is(err, link.ErrKey) && !errors.Is(err, link.ErrLoggedOut) {
				c.log("The available connection upgrades couldn't be read: %v", err)
			}
			c.tell()
		}
	})
}

func (c *Control) upgrades() []ProductUpgrade {
	var all []ProductUpgrade
	for _, offered := range c.migrationOffers {
		if c.activeProduct(offered.ID) || slices.Contains(c.settings.Leaving, offered.ID) {
			continue
		}
		row := ProductUpgrade{ID: offered.ID, Name: offered.Name}
		p := c.productLinks[offered.ID]
		if p != nil && p.upgrade != nil && !p.upgrade.failed {
			row.Why = "CloudReady is switching this connection."
		} else if _, err := c.upgradeFolder(offered.ID); err != nil {
			row.Why = err.Error()
		} else {
			row.Ready = true
			if p != nil {
				row.Why = p.accessError
			}
		}
		all = append(all, row)
	}
	return all
}

// BeginProductUpgrade reviews the bound product and its existing folder without opening a new stream.
func (c *Control) BeginProductUpgrade(id string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.canPair(); err != nil {
		return err
	}
	i := slices.IndexFunc(c.migrationOffers, func(one protocol.MigrationProduct) bool { return one.ID == id })
	if !c.legacy || c.linked == "" || c.activeProduct(id) || slices.Contains(c.settings.Leaving, id) || i < 0 {
		return errors.New("CloudReady offers no key of its own for this product now")
	}
	offered := c.migrationOffers[i]
	folder, err := c.upgradeFolder(id)
	if err != nil {
		return err
	}
	p := pairing{id: rand.Text(), server: c.settings.Server, product: protocol.Product{ID: id, Name: offered.Name},
		place: Place{Path: folder}, upgrade: &offered, legacyKey: c.linked}
	c.pairing = p
	c.tell()
	return nil
}

func (c *Control) upgradeFolder(id string) (string, error) {
	if c.broken != nil {
		return "", errors.New("repair the local settings before upgrading")
	}
	if len(c.settings.People) != 0 {
		return "", errors.New("legacy personal rules cannot be transferred automatically; review them in CloudReady before upgrading")
	}
	p := c.settings.Product(id)
	if p == nil || p.Folder == "" {
		return "", errors.New("give this product a dedicated folder before upgrading")
	}
	if err := c.sharedFolder(c.settings, p); err != nil {
		return "", err
	}
	for _, a := range c.live {
		if a.scope != nil || a.product.ID != id || a.ctx.Err() != nil {
			continue
		}
		if !c.canAdopt(a, p.Folder) {
			return "", errors.New("finish the existing personal agent or terminal handoff for this product before upgrading")
		}
	}
	return p.Folder, nil
}

func (c *Control) canAdopt(a *agent, folder string) bool {
	if a.by == "" || !a.only || a.folder != folder || c.sandbox(a.settings) != protocol.SandboxOn || a.closing || a.due {
		return false
	}
	if a.takes != nil {
		saved := c.starts.find(a.start)
		return saved != nil && saved.Ended != ""
	}
	return true
}

func (c *Control) claimUpgrade(p pairing) error {
	store := c.config.Store
	c.mu.Lock()
	folder, err := c.upgradeFolder(p.product.ID)
	if err == nil && folder != p.place.Path {
		err = errors.New("the product folder changed while you reviewed the upgrade")
	}
	c.mu.Unlock()
	if err != nil {
		return err
	}
	candidate, installation, err := store.StageProductMigration(p.server, p.legacyKey, folder, *p.upgrade)
	if err != nil {
		return err
	}
	ctx, done := context.WithTimeout(c.life, time.Minute)
	defer done()
	paired, err := link.NewClient(p.server, p.legacyKey, c.config.Version).StageMigration(ctx, protocol.MigrationClaim{
		Product: p.product.ID, Credential: candidate.Credential, Installation: installation,
	})
	if err != nil {
		return err
	}
	if paired.Product.ID != p.product.ID || paired.Computer != candidate.Computer {
		return errors.New("CloudReady returned a different connection")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.ending || c.activeProduct(candidate.Product.ID) {
		return nil
	}
	c.startMigration(candidate)
	return nil
}

// restoreMigrations tries a previously approved candidate after restart, including when the final legacy key has expired.
func (c *Control) restoreMigrations() {
	all, err := c.config.Store.ProductMigrations()
	if err != nil {
		c.log("The pending connection upgrades couldn't be read: %v", err)
		return
	}
	credential, err := c.config.Store.Credential()
	if err != nil {
		return
	}
	for _, candidate := range all {
		id := candidate.Product.ID
		if c.activeProduct(id) || credential != "" && !candidate.MatchesLegacy(credential) {
			continue
		}
		if slices.Contains(c.settings.Leaving, id) {
			c.startMigration(candidate) // recover the key only to disconnect if CloudReady had already switched
		} else if folder, err := c.upgradeFolder(id); err == nil && folder == candidate.Folder {
			c.startMigration(candidate)
		}
	}
}

func (c *Control) startMigration(candidate settings.MigrationCandidate) {
	if old := c.productLinks[candidate.Product.ID]; old != nil {
		c.dropProductLink(old)
	}
	p := &productLink{
		control: c, record: settings.ProductBinding{ProductConnection: candidate.ProductConnection, Approved: candidate.Approved},
		back: make(chan struct{}), out: link.NewOutbox(), upgrade: &migrationRun{candidate: candidate},
	}
	var err error
	p.starts, err = recall(c.config.Store.ProductStarts(candidate.ProductConnection))
	if err != nil {
		c.log("The list of starts for %s couldn't be read: %v", candidate.Product.Name, err)
	}
	c.productLinks[p.id()] = p
	p.connect(c.online, nil)
	c.tell()
}

func (p *productLink) abortMigration(err error) {
	c := p.control
	if p.upgrade == nil || p.upgrade.failed {
		return
	}
	p.upgrade.failed, p.status, p.accessError = true, link.Status{State: link.LoggedOut}, err.Error()
	p.transport.cancel()
	held := p.upgrade.held
	p.upgrade.held = nil
	c.settleLegacyDisconnects()
	if c.status.State == link.Connected && !c.ending {
		for _, m := range held {
			c.begin(nil, m)
		}
	}
	signal(c.reload)
	c.tell()
}

// adoptMigration is called after CloudReady selected the scoped dispatcher. All process and request IDs stay in place.
func (p *productLink) adoptMigration(hello protocol.Hello) error {
	c := p.control
	c.read()
	got, err := c.config.Store.PromoteProductMigration(p.upgrade.candidate)
	if err != nil {
		return fmt.Errorf("CloudReady upgraded the connection, but Outpost couldn't save its key: %w", err)
	}
	folder, _ := c.settings.FolderOf(p.id())
	p.record, p.upgrade = got, nil
	if got.Approved {
		for _, old := range c.starts.all {
			if old.Product == p.id() && p.starts.find(old.Start) == nil {
				p.starts.all = append(p.starts.all, old)
			}
		}
	}
	var replay []protocol.FromComputer
	for _, a := range c.live {
		if a.scope != nil || a.product.ID != p.id() {
			continue
		}
		advertised := slices.ContainsFunc(hello.Agents, func(seen protocol.AgentState) bool {
			return seen.Start == a.start && !seen.State.Ends()
		})
		if !advertised || !c.canAdopt(a, folder) || c.sharedFor(p, p.id()) != nil {
			a.stop()
			continue
		}
		a.scope, a.takes = p, nil
		if got.ProductOnly {
			a.by, a.whose = "Product", a.start
		}
		c.saveFor(a, a.told())
		replay = append(replay, protocol.Agent(a.told()))
		for _, q := range a.asks {
			replay = append(replay, q.message)
		}
		for _, n := range a.needs {
			replay = append(replay, n.message)
		}
		for _, id := range slices.Sorted(maps.Keys(a.answered)) {
			replay = append(replay, protocol.Answered{Request: id, Allow: a.answered[id]})
		}
		if a.newKey != nil {
			replay = append(replay, protocol.NewKey{Start: a.start})
		}
	}
	p.out.Restart(replay...)
	if got.Disconnecting {
		p.sendLeave()
	}
	c.saved(p.starts.told(hello.Agents...))
	c.saved(p.starts.save())
	c.tellProducts()
	if c.status.State == link.LoggedOut {
		signal(c.reload)
	}
	c.log("Upgraded the connection for %s", p.record.Product.Name)
	return nil
}

// clearMigrationLeave clears the legacy fence after the scoped binding durably owns the disconnect.
func (c *Control) clearMigrationLeave(id string) {
	if !slices.Contains(c.settings.Leaving, id) {
		return
	}
	now, err := c.config.Store.Change(func(s *settings.Settings) error {
		s.Leaving = slices.DeleteFunc(s.Leaving, func(one string) bool { return one == id })
		return nil
	})
	if err != nil {
		c.log("The pending legacy disconnect for %s couldn't be cleared: %v", id, err)
		return
	}
	c.settings = now
}
