package control

import (
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/link"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

// meet is what CloudReady says about this computer at the start of a connection.
func (c *Control) meet(as protocol.Connected) {
	before := c.runner
	c.runner, c.called = as.Runner, as.Name
	if kept := c.settings.Runner; kept != "" && kept != as.Runner && before != as.Runner {
		c.log("CloudReady says that someone else runs this computer now. No agent starts until you log out and in again")
	}
	c.stopOthers()
	c.tell()
}

// has is what CloudReady says about the products of this computer. It only names them: what opens anything is in the settings.
func (c *Control) has(all []protocol.ForProduct) {
	c.read()
	if c.broken != nil {
		return
	}
	all = slices.DeleteFunc(append([]protocol.ForProduct{}, all...), func(one protocol.ForProduct) bool { return c.activeProduct(one.ID) })
	now := c.settings
	now.Products = slices.Clone(now.Products)
	// After the update to a folder for each product, those that were here before go on in the one folder of all
	before := untold(now)
	if now.Runner == "" {
		now.Runner = c.runner
	}
	c.wanted = all
	for _, one := range all {
		if slices.Contains(now.Leaving, one.ID) {
			c.out.Put(protocol.Leave{Product: one.ID})
			continue
		}
		if p := now.Product(one.ID); p != nil {
			p.Name, p.Refused = one.Name, p.Refused && one.Others != protocol.Nobody
		} else if before {
			now.Products = append(now.Products, settings.Product{ID: one.ID, Name: one.Name, Others: protocol.No})
		}
	}
	gone := func(id string) bool {
		if slices.Contains(now.Leaving, id) && c.upgradingProduct(id) {
			return false // a missing legacy row can also mean the candidate has been promoted
		}
		p := c.productLinks[id]
		return c.productBroken == nil && (p == nil || p.record.Credential == "" || p.upgrade != nil && !p.handingOff()) && !c.claiming(id) && !slices.ContainsFunc(all, func(one protocol.ForProduct) bool { return one.ID == id })
	}
	maps.DeleteFunc(c.closed, func(id string, _ bool) bool { return gone(id) })
	now.Leaving = slices.DeleteFunc(slices.Clone(now.Leaving), gone)
	var over []string
	for _, p := range now.Products {
		if gone(p.ID) {
			over = append(over, p.ID)
			c.log("CloudReady disconnected %s from this computer", p.Name)
		}
	}
	if c.forget(over, false) == nil {
		now.Products = slices.DeleteFunc(now.Products, func(p settings.Product) bool { return gone(p.ID) })
	}
	people := c.peopleOf(all)
	people(&now)
	if !reflect.DeepEqual(now, c.settings) {
		found, err := c.config.Store.Change(func(s *settings.Settings) error {
			s.Runner, s.Products, s.Leaving = now.Runner, now.Products, now.Leaving
			people(s)
			return nil
		})
		if err != nil { // the agents of the runner go on without it, and those of others need what is in the file
			c.log("The settings couldn't be changed: %v", err)
			return
		}
		c.settings = found
		c.askAgain()
		c.lookAgain()
	}
	// A question is over when its product is gone, and another one when it says something else about others
	if i := slices.IndexFunc(all, func(one protocol.ForProduct) bool { return one.ID == c.asked }); c.asked != "" && (i < 0 || all[i].Others != c.askedOthers) {
		c.unask()
	}
	c.askOpen()
	c.tellProducts()
	c.tell()
}

// activeProduct says whether CloudReady work for this product must use its scoped link.
func (c *Control) activeProduct(id string) bool {
	p := c.productLinks[id]
	return p != nil && p.upgrade == nil && p.record.Credential != ""
}

func (c *Control) legacyProduct(id string) bool {
	p := c.productLinks[id]
	return p == nil || p.upgrade != nil || p.record.Credential == "" && slices.ContainsFunc(c.wanted, func(one protocol.ForProduct) bool { return one.ID == id })
}

// accountMayHave says whether a product can be one of the account that this computer is logged in to. Until CloudReady named those, each one can.
func (c *Control) accountMayHave(id string) bool {
	return c.wanted == nil || slices.ContainsFunc(c.wanted, func(one protocol.ForProduct) bool { return one.ID == id })
}

func (c *Control) legacyFolder() string {
	if c.settings.CommonFolder != "" {
		return settings.Show(c.settings.CommonFolder)
	}
	for _, p := range c.settings.Products {
		if c.legacyProduct(p.ID) && p.Folder != "" {
			return settings.Show(p.Folder)
		}
	}
	return ""
}

// Products supplies only the member grants for this binding.
func (p *productLink) has(all []protocol.ForProduct) {
	p.wanted = nil
	for _, one := range all {
		if one.ID == p.id() {
			p.wanted = &one
			break
		}
	}
	if operator := p.record.Operator; p.version < protocol.ProductOnly && operator != "" && !p.eligibleOperator(operator) {
		if err := p.control.config.Store.ChangeProductBinding(p.record.ProductConnection, func(b *settings.ProductBinding) {
			if b.Operator == operator {
				b.Operator = ""
			}
		}); err != nil {
			p.control.log("The web operator for %s couldn't be cleared: %v", p.record.Product.Name, err)
		} else {
			p.record.Operator = ""
			p.line.Renew()
		}
	}
	p.control.tell()
}

// untold says that these settings are from before there were folders for products, and that no CloudReady has named the products since.
func untold(s settings.Settings) bool {
	return s.Runner == "" && len(s.Products) == 0 && s.CommonFolder != ""
}

// products are what CloudReady hears about those that are here.
func (c *Control) productsFor(scope *productLink) []protocol.ToldProduct {
	list := []protocol.ToldProduct{}
	for _, p := range c.settings.Products {
		if scope == nil && !c.legacyProduct(p.ID) || scope != nil && p.ID != scope.id() {
			continue
		}
		one := protocol.ToldProduct{Product: p.ID, Others: p.Others, Alone: c.settings.Alone(p.ID)}
		if scope != nil {
			one.Others = protocol.No
			if scope.record.Approved && c.sharedFolder(c.settings, &p) == nil {
				one.Others = protocol.Yes
			}
		}
		if folder, _ := c.settings.FolderOf(p.ID); folder != "" {
			one.Folder = settings.Show(folder)
		}
		list = append(list, one)
	}
	if scope != nil {
		return list
	}
	for _, j := range c.open() {
		if i := slices.IndexFunc(list, func(one protocol.ToldProduct) bool { return one.Product == j.Product }); i < 0 {
			list = append(list, protocol.ToldProduct{Product: j.Product, Others: protocol.StillAsked})
		} else if !j.Refused {
			list[i].Others = protocol.StillAsked
		}
	}
	return list[:min(len(list), protocol.MaxProducts)]
}

// tellProducts says it when that is different.
func (c *Control) tellProducts() {
	if now := c.productsFor(nil); c.speaks >= protocol.Sharing && !slices.Equal(now, c.told) {
		c.told = now
		c.out.Put(protocol.ProductsHere{Products: now})
	}
	c.discoverAccountsDue(time.Now())
}

// tellPrompt tells a CloudReady before Telling what the person tells every agent here, when somebody changed that in the settings.
func (c *Control) tellPrompt() {
	if now := c.settings.Prompt; c.speaks == protocol.Sharing && now != c.prompted {
		c.prompted = now
		c.out.Put(protocol.Prompt{Prompt: now})
	}
}

// onlyTold says whether nothing is different but what has a message of its own: the products with their folders, and the starting prompt.
func onlyTold(a, b settings.Settings) bool {
	if reflect.DeepEqual(a, b) {
		return false
	}
	a.Products, b.Products, a.CommonFolder, b.CommonFolder, a.Prompt, b.Prompt = nil, nil, "", "", "", ""
	a.MemoryLimit, b.MemoryLimit = "", "" // CloudReady doesn't know it
	return reflect.DeepEqual(a, b)
}

// folderOf is where the agents of a product work, and whether that is only for this product.
func (c *Control) folderOf(product string) (string, bool) {
	if c.settings.Product(product) == nil && (c.speaks < protocol.Sharing || untold(c.settings)) { // nobody could say yet which products there are
		return c.settings.CommonFolder, false
	}
	return c.settings.FolderOf(product)
}

// shared says why no agent of someone else can work on a product here, or nothing. It looks at how the folders are now.
func (c *Control) shared(product string) error { return c.sharedFor(nil, product) }

func (c *Control) sharedFor(scope *productLink, product string) error {
	s := c.settings
	p := s.Product(product)
	switch {
	case scope != nil && (!scope.current() || scope.id() != product || scope.status.State == link.LoggedOut || scope.record.Disconnecting):
		return errors.New("the product connection is gone")
	case scope == nil && (s.Runner == "" || s.Runner != c.runner):
		return errors.New("it isn't sure who runs this computer")
	case scope != nil && scope.version >= protocol.ProductOnly && (len(s.People) != 0 || scope.record.Operator != ""):
		return errors.New("legacy personal rules require an explicit reviewed upgrade before product-only work can run")
	case p == nil:
		return errors.New("this computer isn't connected to that product")
	case scope != nil && !scope.record.Approved, scope == nil && p.Others != protocol.Yes:
		return fmt.Errorf("nobody at this computer agreed to agents of others for %s", p.Name)
	}
	return c.sharedFolder(s, p)
}

func (c *Control) sharedFolder(s settings.Settings, p *settings.Product) error {
	switch {
	case c.sandbox(s) != protocol.SandboxOn:
		return errors.New("turn on the sandbox to let other people run agents here")
	case p.Folder == "":
		return fmt.Errorf("%s has no folder of its own", p.Name)
	}
	if other := s.Beside(p.ID); other != nil {
		return fmt.Errorf("the folder of %s is that of %s too, or one of them is in the other", p.Name, other.Name)
	}
	return c.leads(p.ID, p.Folder, c.config.Programs...)
}

// leads says why the folder of a product isn't the one any more that was chosen, or nothing. An agent of another product can work around it, so it could have
// put a link there that leads to logins, or to what is of somebody else.
func (c *Control) leads(product, folder string, programs ...string) error {
	found, err := c.config.Store.Usable(folder, programs...)
	if err != nil {
		return err
	}
	// A junction of Windows isn't followed above. One that was there before is fine, but not where agents of another product could make it
	if found != folder || slices.ContainsFunc(c.settings.Products, func(other settings.Product) bool {
		theirs, _ := c.settings.FolderOf(other.ID)
		return other.ID != product && theirs != "" && settings.Linked(theirs, folder)
	}) {
		return fmt.Errorf("%s leads somewhere else now", settings.Show(folder))
	}
	return nil
}

// stopOthers stops the agents of others that couldn't start any more as they are. Those of the runner keep what they started with.
func (c *Control) stopOthers() {
	for _, a := range c.live {
		if a.by == "" || a.ctx.Err() != nil {
			continue
		}
		err := c.sharedFor(a.scope, a.product.ID)
		if folder, _ := c.folderOf(a.product.ID); err == nil && folder != a.folder {
			err = fmt.Errorf("%s has another folder now", a.product.Name)
		}
		if err == nil {
			err = c.holds(a)
		}
		if err != nil {
			c.log("Stopping %s: %v", a.about(), err)
			a.stop()
			continue
		}
		for _, one := range a.helpers {
			if err := c.holdsAs(a, one.kind, one.settings); err != nil {
				c.log("Stopping what %s does for %s: %v", one.kind.Name, a.who(), err)
				one.stop()
			}
		}
	}
}
