package control

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/ask"
	"github.com/oknormal/cloudready-outpost/internal/docker"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/sandbox"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

// Joining is a product about which the person at this computer has to decide something: whether it is connected at all, or whether others can use it here.
// Until they said yes, nothing starts for it. It is only kept while Outpost runs, so an open question comes again after that.
type Joining struct {
	Product string `json:"product"` // its id
	Name    string `json:"name"`
	// Connected says that it is connected already, and that this is only about others.
	Connected bool            `json:"connected"`
	Others    protocol.Wanted `json:"others"`
	People    int             `json:"people"`
	// Refused says that they said "Only for me" before. It doesn't come up by itself then, and only when they want to answer again.
	Refused bool `json:"refused"`
	// Folder says that it has one of its own already, which others can use.
	Folder bool `json:"folder"`
}

// Question is what the person reads. With `others`, Yes lets others use it.
func (j Joining) Question(s settings.Settings, noSandbox bool) (q ask.Question, others bool) {
	others = j.Others != protocol.Nobody && !noSandbox
	if j.Connected {
		q = ask.Question{Title: fmt.Sprintf("Let others use this computer for %s?", j.Name), Yes: "Let them use it", No: "Only for me"}
	} else {
		q = ask.Question{Title: fmt.Sprintf("Connect this computer to %s?", j.Name), Yes: "Connect", No: "Don’t connect",
			Text: fmt.Sprintf("Agents of the product %s can then run here.", j.Name)}
		if others {
			q.Other = "Only for me"
		}
	}
	if text := WhoElse(j.Others, j.People, s.Sandbox, noSandbox); text != "" {
		if q.Text != "" {
			q.Text += "\n\n"
		}
		q.Text += text
	}
	return q, others
}

// WhoElse says who else could use this computer, and what of it, or nothing when nobody can.
func WhoElse(others protocol.Wanted, people int, sandbox protocol.Sandbox, noSandbox bool) string {
	switch {
	case others == protocol.Nobody || others == "":
		return ""
	case noSandbox:
		return "Others can’t use it, because there is no sandbox on this system."
	}
	who := fmt.Sprintf("%d people can use it", people)
	switch {
	case people == 1:
		who = "1 person can use it"
	case people == 0 && others == protocol.Everyone:
		who = "Whoever joins the product can use it"
	}
	if others == protocol.Everyone && people > 0 {
		who += ", and whoever joins the product later"
	}
	text := who + ". Their agents use your logins for the agents you enable and Git."
	if sandbox == protocol.SandboxOff {
		text += " That starts once the sandbox is on. It is off now."
	}
	return text
}

// joining is what there is to decide about a product that CloudReady named, or nil.
func (c *Control) joining(one protocol.ForProduct) *Joining {
	j := &Joining{Product: one.ID, Name: one.Name, Others: one.Others, People: one.People}
	p := c.settings.Product(one.ID)
	if p == nil {
		return j
	}
	if one.Others == protocol.Nobody || p.Others == protocol.Yes || c.config.NoSandbox {
		return nil
	}
	j.Connected, j.Refused, j.Folder = true, p.Refused, c.settings.Alone(p.ID)
	return j
}

// open are all of them, in the order of CloudReady.
func (c *Control) open() []Joining {
	list := []Joining{}
	if c.broken != nil {
		return list
	}
	for _, one := range c.wanted {
		if slices.Contains(c.settings.Leaving, one.ID) || !c.legacyProduct(one.ID) {
			continue
		}
		if j := c.joining(one); j != nil {
			list = append(list, *j)
		}
	}
	return list
}

func (c *Control) openOf(product string) *Joining {
	list := c.open()
	if i := slices.IndexFunc(list, func(j Joining) bool { return j.Product == product }); i >= 0 {
		return &list[i]
	}
	return nil
}

var errAnswered = errors.New("that doesn't wait for an answer any more")

// Agreed is the yes of the person at this computer to a Joining.
type Agreed struct {
	// About is what they read, which is all that it counts for.
	About Joining `json:"about"`
	// Others says that others can use it too, and not only them.
	Others bool `json:"others"`
	// Folder is what Folders gave, or empty for a product that has one.
	Folder string `json:"folder"`
}

// Connect does what they agreed to: all of it, or nothing.
func (c *Control) Connect(yes Agreed) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.read()
	product, folder, asked := yes.About.Product, yes.Folder, yes.About.Others != protocol.Nobody
	j := c.openOf(product)
	if j == nil || j.Connected != yes.About.Connected || yes.Others && (!asked || j.Others == protocol.Nobody || c.config.NoSandbox) {
		return errAnswered
	}
	others := yes.Others
	f := c.folders()
	if folder != "" {
		if found, err := c.config.Store.Usable(folder, c.config.Programs...); err != nil {
			return err
		} else {
			folder = found
		}
	}
	now, err := c.config.Store.Change(func(s *settings.Settings) error {
		p := s.Product(product)
		if folder == "" && (p == nil || others && !s.Alone(product)) {
			return fmt.Errorf("%s needs a folder of its own", j.Name)
		}
		if folder != "" {
			if err := s.InTheWay(product, j.Name, folder, true, f.worked()); err != nil {
				return err
			}
			p = s.Give(product, j.Name, folder)
		}
		p.Others, p.Refused = protocol.No, !others && asked
		if others {
			p.Others = protocol.Yes
		}
		return nil
	})
	if err != nil {
		c.log("%s wasn't connected: %v", j.Name, err)
		return err
	}
	c.settings = now
	who := "only for who runs this computer"
	if others {
		who = "also for others"
	}
	where, _ := now.FolderOf(product)
	c.log("Agreed on this computer to %s, %s, in %s", j.Name, who, settings.Show(where))
	c.decided(product)
	return nil
}

// Leave is "Don't connect", or the end of a product that was connected: its agents here stop, and it is forgotten. Its folder stays as it is.
func (c *Control) Leave(product string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.leave(product)
}

// leave disconnects a legacy product with the controller lock held.
func (c *Control) leave(product string) error {
	c.read()
	if !c.legacyProduct(product) {
		return errors.New("disconnect this product in Outpost Settings")
	}
	if slices.Contains(c.settings.Leaving, product) || c.settings.Product(product) == nil && c.openOf(product) == nil {
		return errAnswered
	}
	if err := c.forget([]string{product}, true); err != nil {
		return err
	}
	c.log("%s isn't connected to this computer any more", product)
	c.out.Put(protocol.Leave{Product: product})
	c.decided(product)
	return nil
}

// settleLegacyDisconnects handles an acknowledged legacy leave once a competing key switch has finished.
func (c *Control) settleLegacyDisconnects() {
	if len(c.settings.Leaving) == 0 || c.legacy && c.wanted == nil {
		return
	}
	finished := func(id string) bool {
		return !c.upgradingProduct(id) && !c.activeProduct(id) && (!c.legacy ||
			!slices.ContainsFunc(c.wanted, func(p protocol.ForProduct) bool { return p.ID == id }))
	}
	if !slices.ContainsFunc(c.settings.Leaving, finished) {
		return
	}
	var over []string
	now, err := c.config.Store.Change(func(s *settings.Settings) error {
		s.Leaving = slices.DeleteFunc(s.Leaving, func(id string) bool {
			if !finished(id) {
				return false
			}
			if s.Product(id) != nil {
				s.Forget(id)
				over = append(over, id)
			}
			return true
		})
		return nil
	})
	if err != nil {
		c.log("The pending product disconnects couldn't be cleared: %v", err)
		return
	}
	c.settings = now
	go c.forgetFiles(over, slices.Clone(c.live))
}

// reaches says whether CloudReady can still start agents for a product here: with its key, with one that is claimed or switched to now, or through the login of
// an account, which can have each product that is in the settings. While the keys can't be read, each product can have one.
func (c *Control) reaches(id string) bool {
	p := c.productLinks[id]
	return c.productBroken != nil || p != nil && p.record.Credential != "" && (p.upgrade == nil || !p.upgrade.failed) || c.claiming(id) || c.legacy && c.settings.Product(id) != nil
}

// claiming says that a key for a product is being fetched. The product can be in the settings by then, and the key not.
func (c *Control) claiming(id string) bool { return c.pairing.busy && c.pairing.product.ID == id }

// sweep deletes what forgetFiles does, for products that this computer isn't connected to any more. Something can be left when Outpost ended right after a
// product was disconnected, and versions up to 0.15.2 left all of it for each product with a key of its own, and the product in the settings. That
// kept its folder from others.
func (c *Control) sweep() {
	keys, broken := c.config.Store.ProductBindings()
	switching, unread := c.config.Store.ProductMigrations()
	if broken != nil || unread != nil {
		return // each of them can be of a product that is connected
	}
	stay := map[string]bool{} // the products
	for _, one := range keys {
		stay[one.Product.ID] = one.Credential != ""
	}
	for _, one := range switching {
		stay[one.Product.ID] = true
	}
	for _, one := range keys {
		if !stay[one.Product.ID] {
			os.Remove(c.config.Store.ProductStarts(one.ProductConnection))
		}
	}
	c.mu.Lock()
	if c.legacy { // Which products the account has is only known once it is connected. See has for those that it hasn't
		for _, p := range c.settings.Products {
			stay[p.ID] = true
		}
	}
	gone := func(p settings.Product) bool { // one that never had a key was of the account, which can be logged in again
		stays, had := stay[p.ID]
		return had && !stays
	}
	if slices.ContainsFunc(c.settings.Products, gone) {
		now, err := c.config.Store.Change(func(s *settings.Settings) error {
			for _, p := range slices.Clone(s.Products) {
				if gone(p) {
					s.Forget(p.ID)
				}
			}
			return nil
		})
		if err != nil {
			c.log("The settings couldn't be changed: %v", err)
		} else {
			c.settings = now
		}
	}
	var over []string
	for _, one := range c.projects.all {
		if !stay[one.Product] && c.settings.Product(one.Product) == nil {
			over = append(over, one.Product)
		}
	}
	c.forgetProjects(over...)
	c.mu.Unlock()
	profiles, images := map[string]bool{}, map[string]bool{}
	for id, stays := range stay {
		if stays {
			profiles[filepath.Base(c.config.Store.BrowserOf(id))], images[id] = true, true
		}
	}
	for folder, stay := range map[string]map[string]bool{c.config.Store.Browser(): profiles, c.images().Images(): images} {
		found, _ := os.ReadDir(folder) // mostly there is none
		for _, one := range found {
			if stay[one.Name()] {
				continue
			}
			if err := os.RemoveAll(filepath.Join(folder, one.Name())); err != nil {
				c.log("The browser or the images of a product couldn't be deleted: %v", err)
			}
		}
	}
}

// sweepTemp deletes leftover test and model discovery folders that are over an hour old.
// Another Outpost on this computer shares the temp folder, and sockets of running agents use outpost-*.
func sweepTemp(tmp string) {
	found, err := os.ReadDir(tmp)
	if err != nil {
		return
	}
	for _, one := range found {
		name := one.Name()
		if !strings.HasPrefix(name, "outpost-test-") && !strings.HasPrefix(name, "outpost-models-") {
			continue
		}
		path := filepath.Join(tmp, name)
		info, err := os.Lstat(path)
		if err != nil || !info.IsDir() || time.Since(info.ModTime()) <= time.Hour {
			continue
		}
		_ = sandbox.Remove(path)
	}
}

// forget stops the agents of products, and takes those out of the settings.
func (c *Control) forget(products []string, locally bool) error {
	var live []*agent
	for _, a := range c.live {
		if slices.Contains(products, a.product.ID) {
			live = append(live, a)
		}
		if slices.Contains(products, a.product.ID) && a.ctx.Err() == nil {
			c.log("Stopping %s: this computer isn't connected to that product any more", a.about())
			a.stop()
		}
	}
	if !locally && !slices.ContainsFunc(products, func(id string) bool { return c.settings.Product(id) != nil }) {
		return nil
	}
	now, err := c.config.Store.Change(func(s *settings.Settings) error {
		for _, id := range products {
			// Keep the folder during a key switch so a committed candidate can reconnect to send its own Leave.
			if s.Product(id) != nil && (!locally || !c.upgradingProduct(id)) {
				s.Forget(id)
			}
			if locally && !slices.Contains(s.Leaving, id) {
				s.Leaving = append(s.Leaving, id)
			}
		}
		return nil
	})
	if err != nil {
		c.log("The settings couldn't be changed: %v", err)
		return err
	}
	c.settings = now
	go c.forgetFiles(products, live)
	return nil
}

// forgetUnreached does forgetFiles for products that nothing connects any more, such as after the account was logged out. Their folders stay in the settings, for
// the next login.
func (c *Control) forgetUnreached() {
	if credential, err := c.config.Store.Credential(); err != nil || credential != "" {
		return // somebody logged in again meanwhile
	}
	var over []string
	for _, p := range c.settings.Products {
		if !c.reaches(p.ID) {
			over = append(over, p.ID)
		}
	}
	go c.forgetFiles(over, slices.Clone(c.live))
}

// forgetFiles deletes what Outpost keeps for the agents of these products: where the person signed in for them, the images that they built, which have the code
// in them, and what is remembered of them. Those that are `live` can use it until they end.
func (c *Control) forgetFiles(products []string, live []*agent) {
	for _, a := range live {
		if slices.Contains(products, a.product.ID) {
			<-a.gone
		}
	}
	for _, id := range products {
		c.forgetFilesOf(id)
	}
}

// forgetFilesOf does that for one product, unless it was connected again meanwhile: another agent can use them then. Folders are put aside first, so that one
// that starts right after this gets new ones. What stays of them when Outpost ends goes with sweep.
func (c *Control) forgetFilesOf(product string) {
	folders := []string{c.config.Store.BrowserOf(product)}
	if images, err := c.images().Where(product); err == nil {
		folders = append(folders, images)
	}
	var aside []string
	c.mu.Lock()
	if c.reaches(product) || slices.ContainsFunc(c.live, func(a *agent) bool { return a.product.ID == product }) {
		c.mu.Unlock()
		return
	}
	for _, folder := range folders {
		to := folder + "-" + rand.Text()
		if err := os.Rename(folder, to); err == nil {
			aside = append(aside, to)
		} else if !errors.Is(err, fs.ErrNotExist) {
			c.log("The browser or the images of a product couldn't be deleted: %v", err)
		}
	}
	if p := c.productLinks[product]; p != nil {
		os.Remove(c.config.Store.ProductStarts(p.record.ProductConnection))
	}
	if c.settings.Product(product) == nil {
		c.forgetProjects(product)
	}
	c.mu.Unlock()
	for _, folder := range aside {
		if err := os.RemoveAll(folder); err != nil {
			c.log("The browser or the images of a product couldn't be deleted: %v", err)
		}
	}
}

func (c *Control) images() docker.Store { return docker.Store{Folder: c.config.Store.Docker()} }

// forgetProjects takes products out of the list of projects.
func (c *Control) forgetProjects(products ...string) {
	if err := c.projects.forget(products); err != nil {
		c.log("The list of projects couldn't be saved: %v", err)
	}
}

// decided takes the question about a product away, wherever it was answered, and tells CloudReady.
func (c *Control) decided(product string) {
	if c.asked == product {
		c.unask()
	}
	delete(c.closed, product)
	c.tellProducts()
	c.tell()
}

// askOpen puts the open questions on the desktop, one after the other. One that was closed stays away until AskProducts.
func (c *Control) askOpen() {
	if c.asks || c.ending {
		return
	}
	c.asks = true
	c.working.Go(func() {
		for c.askNext() {
		}
	})
}

// AskProducts brings all questions about products back, such as after they were closed.
func (c *Control) AskProducts() {
	c.mu.Lock()
	defer c.mu.Unlock()
	clear(c.closed)
	c.askOpen()
}

// askNext asks one, and says whether there can be another.
func (c *Control) askNext() bool {
	c.mu.Lock()
	list := slices.DeleteFunc(c.open(), func(j Joining) bool { return j.Refused || c.closed[j.Product] })
	if len(list) == 0 || c.life.Err() != nil {
		c.asks, c.asked = false, ""
		c.mu.Unlock()
		return false
	}
	j := list[0]
	ctx, over := context.WithCancel(c.life)
	c.asked, c.askedOthers, c.unask = j.Product, j.Others, over
	c.mu.Unlock()
	defer over()

	answered := c.askProduct(ctx, j)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.asked = ""
	if !answered && ctx.Err() == nil {
		c.closed[j.Product] = true
	}
	return true
}

// askProduct asks all that there is to know about one, and says whether that was answered.
func (c *Control) askProduct(ctx context.Context, j Joining) bool {
	q, others := j.Question(c.now(), c.config.NoSandbox)
	answer, err := c.config.Desktop.Ask(ctx, q)
	if err != nil && ctx.Err() == nil {
		c.log("The question about %s can't be shown on the desktop: %v. Run \"outpost connect\" to answer it", j.Name, err)
	}
	if err != nil || answer == ask.None || ctx.Err() != nil {
		return false
	}
	switch {
	case answer == ask.No && !j.Connected:
		return c.Leave(j.Product) == nil
	case answer != ask.Yes:
		others = false
	}
	folder, undo := "", func() {}
	if !j.Connected || others && !j.Folder {
		if folder, undo = c.asksFolder(ctx, j.Product, j.Name, true); folder == "" {
			return false
		}
	}
	if err := c.Connect(Agreed{About: j, Others: others, Folder: folder}); err != nil {
		undo()
		return false
	}
	return true
}

// nothingOpen takes all questions about products away.
func (c *Control) nothingOpen() {
	c.wanted = nil
	clear(c.closed)
	if c.asked != "" {
		c.unask()
	}
	c.tell()
}
