package control

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/link"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

// PairingReview exposes only what the operator is reviewing. The code remains in the controller.
type PairingReview struct {
	ID        string `json:"id,omitempty"`
	Product   string `json:"product,omitempty"`
	ProductID string `json:"productId,omitempty"`
	Folder    string `json:"folder,omitempty"`
	About     string `json:"about,omitempty"`
	Rotation  bool   `json:"rotation,omitempty"`
	Upgrade   bool   `json:"upgrade,omitempty"`
	Target    string `json:"target,omitempty"`
	Busy      bool   `json:"busy,omitempty"`
	Wrong     string `json:"wrong,omitempty"`
}

type pairing struct {
	id           string
	code         string
	server       string
	product      protocol.Product
	place        Place
	legacyCommon bool
	rotation     *settings.ProductConnection
	upgrade      *protocol.MigrationProduct
	legacyKey    string
	busy         bool
	wrong        string
}

func (p pairing) review() PairingReview {
	found := PairingReview{ID: p.id, Product: p.product.Name, ProductID: p.product.ID, About: p.place.Says, Rotation: p.rotation != nil, Upgrade: p.upgrade != nil, Busy: p.busy, Wrong: p.wrong}
	if p.rotation != nil {
		found.Target = p.rotation.Product.ID
	} else if p.upgrade != nil {
		found.Target = p.product.ID
	}
	if p.place.Path != "" {
		found.Folder = settings.Show(p.place.Path)
	}
	return found
}

// ProductAccess is the machine operator's decision for the scoped connection.
type ProductAccess struct {
	ID            string            `json:"id"`
	Name          string            `json:"name"`
	Server        string            `json:"server"`
	Link          link.Status       `json:"link"`
	Active        bool              `json:"active"`
	Upgrading     bool              `json:"upgrading,omitempty"`
	Disconnecting bool              `json:"disconnecting,omitempty"`
	Folder        string            `json:"folder"`
	Sandbox       string            `json:"sandbox"`
	Allowed       bool              `json:"allowed"`
	CanAllow      bool              `json:"canAllow"`
	Grant         string            `json:"grant,omitempty"`
	Users         []protocol.Person `json:"users,omitempty"`
	Operator      string            `json:"operator,omitempty"`
	Wrong         string            `json:"wrong,omitempty"`
}

func (c *Control) pairingAvailable() bool {
	return !c.ending && c.broken == nil && c.productBroken == nil
}

// BeginPairing resolves the code without consuming it.
func (c *Control) BeginPairing(code string) error { return c.beginPairing("", code) }

// BeginProductRotation reviews a replacement code for the selected binding.
func (c *Control) BeginProductRotation(id, code string) error { return c.beginPairing(id, code) }

var errPairing = errors.New("Outpost is connecting a product right now. Try again in a moment")

// canPair says why no connection can be reviewed now. The window asks for none then, and a command says it.
func (c *Control) canPair() error {
	switch {
	case c.ending:
		return errors.New("Outpost is stopping")
	case c.broken != nil:
		return c.broken
	case c.productBroken != nil:
		return c.productBroken
	case c.pairing.busy:
		return errPairing
	}
	return nil
}

func (c *Control) beginPairing(id, code string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.canPair(); err != nil {
		return err
	}
	if c.pairing.product.ID != "" {
		return errPairing
	}
	p := pairing{id: rand.Text(), server: c.settings.Server, busy: true}
	if id != "" {
		binding := c.productLinks[id]
		if binding == nil || !binding.current() || binding.upgrade != nil || binding.record.Disconnecting {
			return errors.New("this product has no key of its own that can be replaced now")
		}
		previous := binding.record.ProductConnection
		p.server, p.rotation = previous.Server, &previous
	}
	code = strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(code), "-", ""))
	if len(code) == 10 {
		code = code[:5] + "-" + code[5:]
	}
	if _, err := protocol.WritePlain(protocol.PairingLook{Code: code}); err != nil {
		c.pairing = pairing{rotation: p.rotation, wrong: link.ErrPairingCode.Error()}
		c.tell()
		return link.ErrPairingCode
	}
	p.code = code
	c.pairing = p
	c.tell()
	c.working.Go(func() {
		ctx := c.life
		var offer protocol.PairingProduct
		pending, err := c.config.Store.PendingConnection(p.server, p.code)
		if err == nil && pending != nil {
			offer.Product = pending.Product
			if pending.PreviousDigest != "" {
				offer.Rotation = &protocol.PairingRotation{Computer: pending.Computer}
			}
		} else if err == nil {
			offer, err = link.NewClient(p.server, "", c.config.Version).LookPairing(ctx, p.code)
		}
		if err == nil {
			switch {
			case p.rotation != nil:
				if offer.Rotation == nil || offer.Product.ID != p.rotation.Product.ID || offer.Rotation.Computer != p.rotation.Computer {
					err = errors.New("this code is for a different connection")
				} else {
					folder, _ := c.now().FolderOf(offer.Product.ID)
					p.product, p.place = offer.Product, Place{Path: folder}
				}
			case offer.Rotation != nil:
				err = errors.New("enter the replacement code under the connected product")
			default:
				p.product = offer.Product
				if pending != nil {
					p.place, _ = c.folders().At(ctx, c.now(), p.product.ID, p.product.Name, pending.Folder, true)
				}
				if p.place.Path == "" {
					if list := c.folders().Suggest(ctx, c.now(), p.product.ID, p.product.Name, true); len(list) > 0 {
						p.place = list[0]
					}
				}
			}
		}
		c.finishPairing(p, err)
	})
	return nil
}

// ChoosePairingFolder asks for the folder on the desktop.
func (c *Control) ChoosePairingFolder(id string) {
	if c.config.Pick == nil {
		return
	}
	c.placePairing(id, func(p pairing) (string, error) {
		from := p.place.Path
		for from != "" {
			if _, err := os.Stat(from); err == nil || filepath.Dir(from) == from {
				break
			}
			from = filepath.Dir(from)
		}
		return c.config.Pick(c.life, "Choose the folder of "+p.product.Name, from)
	})
}

// SetPairingFolder is for one that was typed in a terminal. When it isn't there yet, it is made once the person agreed to the connection.
func (c *Control) SetPairingFolder(id, folder string) {
	c.placePairing(id, func(pairing) (string, error) { return folder, nil })
}

func (c *Control) placePairing(id string, choose func(pairing) (string, error)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	p := c.pairing
	if !c.pairingAvailable() || p.busy || p.id != id || p.product.ID == "" || p.rotation != nil || p.upgrade != nil {
		return
	}
	c.pairing.busy = true
	c.tell()
	c.working.Go(func() {
		folder, err := choose(p)
		if err == nil && folder != "" {
			at := c.folders().At
			if _, missing := os.Stat(folder); errors.Is(missing, os.ErrNotExist) {
				at = c.folders().newAt
			}
			place, failed := at(c.life, c.now(), p.product.ID, p.product.Name, folder, true)
			if err = failed; err == nil {
				p.place = place
			}
		}
		c.finishPairing(p, err)
	})
}

// ConnectPairing claims the code after the explicit approval of the product and folder shown in the window.
func (c *Control) ConnectPairing(id string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	p := c.pairing
	if !c.pairingAvailable() || p.busy || p.id != id || p.product.ID == "" || p.rotation == nil && p.place.Path == "" {
		return
	}
	if p.rotation == nil && p.upgrade == nil && (c.activeProduct(p.product.ID) || c.legacy && c.legacyProduct(p.product.ID) &&
		(c.settings.Product(p.product.ID) != nil || c.openOf(p.product.ID) != nil)) {
		c.pairing.wrong = "This product is connected already."
		c.tell()
		return
	}
	p.legacyCommon = c.legacy && c.speaks < protocol.Sharing
	c.pairing.busy = true
	c.tell()
	c.working.Go(func() {
		var err error
		switch {
		case p.upgrade != nil:
			err = c.claimUpgrade(p)
		case p.rotation != nil:
			err = c.claimRotation(p)
		default:
			err = c.claimProduct(p)
		}
		if err == nil {
			c.Reload()
			p = pairing{id: p.id}
		} else if errors.Is(err, link.ErrPairingCode) {
			p = pairing{id: p.id, rotation: p.rotation}
		}
		c.finishPairing(p, err)
	})
}

func (c *Control) CancelPairing() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.pairing.busy {
		c.pairing = pairing{}
		c.tell()
	}
}

func (c *Control) finishPairing(p pairing, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if p.id != c.pairing.id {
		return
	}
	p.busy, p.wrong = false, ""
	if err != nil {
		p.wrong = err.Error()
	}
	c.pairing = p
	c.settleLegacyDisconnects()
	c.tell()
}

func (c *Control) claimProduct(p pairing) error {
	store := c.config.Store
	unlock, err := store.LockProductConnections()
	if err != nil {
		return err
	}
	defer func() {
		if unlock != nil {
			unlock()
		}
	}()
	now, err := store.Load()
	if err != nil {
		return err
	}
	if now.Server != p.server {
		return errors.New("CloudReady changed while you reviewed the connection. Enter the code again.")
	}
	if err := p.checkFolder(now, p.place.Path, c.folders().worked()); err != nil {
		return err
	}
	undo, err := c.folders().Make(p.place)
	if err != nil {
		return err
	}
	path, err := store.Usable(p.place.Path, c.config.Programs...)
	if err != nil || path != p.place.Path {
		undo()
		return fmt.Errorf("the chosen folder is no longer usable: %s", settings.Show(p.place.Path))
	}
	pending, installation, err := store.StageProductConnection(p.server, p.code, p.product, path, nil)
	if err != nil {
		undo()
		return err
	}
	unlock()
	unlock = nil
	ctx, done := context.WithTimeout(c.life, time.Minute)
	defer done()
	paired, err := link.NewClient(p.server, "", c.config.Version).Pair(ctx, protocol.Pairing{
		Code: p.code, Credential: pending.Credential, Name: c.config.Computer, System: c.config.System, Installation: installation,
	})
	if err != nil {
		if errors.Is(err, link.ErrPairingCode) {
			undo()
		}
		return err
	}
	if paired.Product.ID != p.product.ID {
		return errors.New("CloudReady returned a different product. Enter a new pairing code.")
	}
	unlock, err = store.LockProductConnections()
	if err != nil {
		return err
	}
	current, err := store.PendingConnection(p.server, p.code)
	if err != nil {
		return err
	}
	if current == nil || *current != pending {
		return errors.New("another pairing replaced the claim on this computer")
	}
	_, err = store.Change(func(s *settings.Settings) error {
		if err := p.checkFolder(*s, path, c.folders().worked()); err != nil {
			return err
		}
		common := s.CommonFolder
		s.Give(paired.Product.ID, paired.Product.Name, path)
		s.CommonFolder = common
		return nil
	})
	if err != nil {
		return err
	}
	if _, err := store.PromoteProductConnection(pending, paired); err != nil {
		return err
	}
	c.log("Paired %s with %s", paired.Product.Name, settings.Show(path))
	return nil
}

func (c *Control) claimRotation(p pairing) error {
	store := c.config.Store
	unlock, err := store.LockProductConnections()
	if err != nil {
		return err
	}
	candidate, installation, err := store.StageProductConnection(p.server, p.code, p.product, p.place.Path, p.rotation)
	unlock()
	if err != nil {
		return err
	}
	ctx, done := context.WithTimeout(c.life, time.Minute)
	defer done()
	paired, err := link.NewClient(p.server, p.rotation.Credential, c.config.Version).Pair(ctx, protocol.Pairing{
		Code: p.code, Credential: candidate.Credential, Name: c.config.Computer, System: c.config.System, Installation: installation,
	})
	if err != nil {
		// A replacement stream can already have proved the candidate while this claim reply was lost.
		all, _ := store.ProductBindings()
		for _, binding := range all {
			if binding.Product.ID == candidate.Product.ID && binding.Credential == candidate.Credential &&
				binding.Server == candidate.Server && binding.Computer == candidate.Computer {
				return nil
			}
		}
		return err
	}
	unlock, err = store.LockProductConnections()
	if err != nil {
		return err
	}
	defer unlock()
	if _, err := store.PromoteProductConnection(candidate, paired); err != nil {
		return err
	}
	c.log("Replaced the connection key for %s", paired.Product.Name)
	return nil
}

func (p pairing) checkFolder(s settings.Settings, path string, worked func(string) string) error {
	if p.legacyCommon && s.CommonFolder != "" && len(s.Common()) == 0 {
		s.Products = append(slices.Clone(s.Products), settings.Product{ID: "_legacy_common_folder", Name: "the account connection"})
	}
	return s.InTheWay(p.product.ID, p.product.Name, path, true, worked)
}

func (c *Control) productAccesses() []ProductAccess {
	all := make([]ProductAccess, 0, len(c.productLinks))
	for _, p := range c.productLinks {
		all = append(all, p.access())
	}
	slices.SortFunc(all, func(a, b ProductAccess) int {
		return strings.Compare(a.ID, b.ID)
	})
	return all
}

func (p *productLink) access() ProductAccess {
	c := p.control
	found := ProductAccess{ID: p.id(), Name: p.record.Product.Name, Server: p.record.Server, Link: p.status,
		Active: p.current() && p.upgrade == nil && p.status.State != link.LoggedOut, Upgrading: p.upgrade != nil && !p.upgrade.failed,
		Disconnecting: p.record.Disconnecting, Allowed: p.record.Approved, Wrong: p.accessError, Operator: p.record.Operator}
	sandbox := c.sandbox(c.settings)
	found.Sandbox = map[protocol.Sandbox]string{
		protocol.SandboxOn: "Sandbox on", protocol.SandboxOff: "Sandbox off", protocol.SandboxNone: "Sandbox unavailable",
	}[sandbox]
	if product := c.settings.Product(p.id()); product != nil {
		found.Folder = settings.Show(product.Folder)
	}
	if one := p.wanted; one != nil {
		found.Name = one.Name
		switch {
		case one.Others == protocol.Nobody:
		case one.Others == protocol.Everyone:
			found.Grant = "Everyone in the product who can use this Outpost"
		case one.People > len(one.Users):
			found.Grant = fmt.Sprintf("%d people in the product", one.People)
		default:
			found.Grant = "Named product members"
		}
		if found.Grant != "" {
			found.Users = others(*one, p.runner, "")
		}
	}
	if p.record.ProductOnly && (len(c.settings.People) != 0 || p.record.Operator != "") {
		found.Wrong = "Legacy personal rules require a reviewed upgrade before product-only work can run."
		return found
	}
	found.CanAllow = !p.record.Disconnecting && found.Grant != "" && p.status.State == link.Connected && sandbox == protocol.SandboxOn && found.Folder != ""
	return found
}

func (p *productLink) eligibleOperator(id string) bool {
	return p.version < protocol.ProductOnly && id != "" && p.wanted != nil && p.wanted.Others != protocol.Nobody &&
		slices.ContainsFunc(p.wanted.Users, func(one protocol.Person) bool { return one.ID == id && id != p.runner })
}

func (p *productLink) canApprove(id string) bool {
	return p.status.State == link.Connected && p.record.Approved && p.record.Operator == id &&
		p.eligibleOperator(id) && p.control.sharedFor(p, p.id()) == nil
}

func (p *productLink) people() []protocol.PersonMay {
	all := []protocol.PersonMay{}
	if p.wanted == nil {
		return all
	}
	for _, one := range p.control.settings.May() {
		if p.eligibleOperator(one.ID) {
			all = append(all, one)
		}
	}
	return all
}

// SetProductAccess changes the local product gate. CloudReady's member grants still apply.
func (c *Control) SetProductAccess(id string, allow bool) error {
	return c.changeProductAccess(id, func(p *productLink, current *settings.ProductBinding) error {
		if allow && !p.access().CanAllow {
			return errors.New("product use requires a grant in CloudReady and a working sandbox")
		}
		if allow {
			product := c.settings.Product(id)
			if product == nil {
				return errors.New("this computer has no folder for the product")
			}
			if err := c.sharedFolder(c.settings, product); err != nil {
				return err
			}
		}
		current.Approved = allow
		if !allow {
			current.Operator = ""
		}
		return nil
	})
}

// SetProductOperator delegates operator-only web approvals to one currently eligible person. An empty ID revokes that delegation.
func (c *Control) SetProductOperator(product, id string) {
	c.changeProductAccess(product, func(p *productLink, current *settings.ProductBinding) error {
		if id != "" && (!current.Approved || !p.access().CanAllow || !p.eligibleOperator(id) || c.sharedFor(p, product) != nil) {
			return errors.New("this person cannot approve access for this product now")
		}
		current.Operator = id
		return nil
	})
}

// changeProductAccess also keeps what is wrong, for the window, which shows it at the product.
func (c *Control) changeProductAccess(id string, change func(*productLink, *settings.ProductBinding) error) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.ending {
		return errors.New("Outpost is stopping")
	}
	c.read()
	p := c.productLinks[id]
	if c.broken != nil {
		return c.broken
	}
	if p == nil || !p.current() || p.upgrade != nil || p.record.Disconnecting {
		return errors.New("this product isn’t connected with a key of its own now")
	}
	updated := p.record
	if err := change(p, &updated); err != nil {
		p.accessError = err.Error()
	} else if err := c.config.Store.ChangeProductBinding(p.record.ProductConnection, func(binding *settings.ProductBinding) {
		binding.Approved, binding.Operator = updated.Approved, updated.Operator
	}); err != nil {
		p.accessError = err.Error()
	} else {
		changedOperator := p.record.Operator != updated.Operator
		p.accessError, p.record.Approved, p.record.Operator = "", updated.Approved, updated.Operator
		c.stopOthers()
		c.lookAgain()
		p.tellProducts()
		if changedOperator {
			p.line.Renew()
		}
	}
	c.tell()
	if p.accessError != "" {
		return errors.New(p.accessError)
	}
	return nil
}

// DisconnectProduct revokes the local grant immediately and retains the key until CloudReady acknowledges the scoped leave.
func (c *Control) DisconnectProduct(id string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.ending || id == "" {
		return errAnswered
	}
	if c.legacyProduct(id) {
		return c.leave(id)
	}
	p := c.productLinks[id]
	if !p.current() || p.record.Disconnecting {
		return errAnswered
	}
	if err := c.config.Store.ChangeProductBinding(p.record.ProductConnection, func(b *settings.ProductBinding) {
		b.Disconnecting, b.Approved, b.Operator = true, false, ""
	}); err != nil {
		return err
	}
	p.record.Disconnecting, p.record.Approved, p.record.Operator = true, false, ""
	p.accessError = ""
	c.stopConnectionAgents(p)
	p.sendLeave()
	c.tell()
	return nil
}
