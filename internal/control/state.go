package control

import (
	"cmp"
	"path/filepath"
	"slices"
	"strings"

	"github.com/oknormal/cloudready-outpost/internal/filter"
	"github.com/oknormal/cloudready-outpost/internal/link"
	ram "github.com/oknormal/cloudready-outpost/internal/memory"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
	"github.com/oknormal/cloudready-outpost/internal/update"
)

// ---- What people see

// State is all of it, at one moment.
type State struct {
	Link           link.Status      `json:"link"`
	Legacy         bool             `json:"legacy,omitempty"`
	CanPair        bool             `json:"canPair,omitempty"`
	CanPickPairing bool             `json:"canPickPairing,omitempty"`
	Pairing        PairingReview    `json:"pairing"`
	ProductAccess  *ProductAccess   `json:"productAccess,omitempty"` // first active link, for a single-product client
	Connections    []ProductAccess  `json:"connections,omitempty"`
	Upgrades       []ProductUpgrade `json:"upgrades,omitempty"`
	// Called is what this computer is called in CloudReady, or how it calls itself while that isn't known.
	Called   string            `json:"called"`
	Settings settings.Settings `json:"settings"`
	// Broken says why the settings can't be read. No agent starts then.
	Broken string `json:"broken"`
	// Sandbox is SandboxNone on a system that has none.
	Sandbox protocol.Sandbox `json:"sandbox"`
	// Graphics says that the setting for the graphics card changes something here.
	Graphics bool `json:"graphics"`
	// NoBrowser is what is in the way of settings.Headless and settings.Debugger, if anything is.
	NoBrowser map[protocol.Permission]string `json:"noBrowser"`
	// Users are who else uses the products, for each product where CloudReady said it.
	Users []Users `json:"users"`
	// Held are the products that start no new agents here, because the person paused or stopped that in CloudReady. Each has its name, and which of both.
	Held   []Held  `json:"held"`
	Agents []Agent `json:"agents"`
	// Kinds are the agents that are turned on here, as CloudReady hears about them.
	Kinds []protocol.Kind `json:"kinds"`
	// Have are all that this computer has, also those that are off, and Found those that are installed and that nobody turned on yet.
	Have        []settings.Kind `json:"have"`
	Found       []settings.Kind `json:"found"`
	Finding     bool            `json:"finding,omitempty"`
	FoundStatus string          `json:"foundStatus,omitempty"`
	// Trial is the test of one of them, if there is one.
	Trial *Trial `json:"trial"`
	// Lost are agents that didn't come back when they were started again with other settings.
	Lost []Lost `json:"lost"`
	// Terminals are the agents of the person that run in terminals, and that CloudReady can migrate now.
	Terminals []Terminal `json:"terminals"`
	// Open are the products that the person has to decide about here.
	Open []Joining `json:"open"`
	// Moves are projects that were moved into the folder of their product, and that UndoMove can bring back, the last one first.
	Moves []Moved `json:"moves"`
	// Moving says that projects are being moved now. Agents that should start wait until that is over.
	Moving bool `json:"moving"`
	// HalfMoved says why projects are only partly moved, or is empty. FinishMove tries it again.
	HalfMoved string `json:"halfMoved"`
	// Worked is where the agents of a product worked last, for each one that is in the folder of all, and from there.
	Worked map[string]string `json:"worked"`
	// Refused are websites that were refused to agents that are here, and that the person can add to the list. Each has a place of its own, and stays there:
	// what is under the mouse must not become another name. An empty one is a free place.
	Refused [Refused]string `json:"refused"`
	// Notice is about logging in or out, such as the code. It is for the window while nobody is logged in.
	Notice string `json:"notice"`
	// Update is whether there is a newer version, and why it isn't installed.
	Update update.State `json:"update"`
	// Memory is how much agents can use and do, and who holds them to that.
	Memory ram.State `json:"memory"`
	// Ending says that Outpost stops its agents and then ends.
	Ending bool `json:"ending"`
}

// Held is a product that starts no new agents here.
type Held struct {
	Name string        `json:"name"`
	Work protocol.Work `json:"work"`
}

func (c *Control) held() []Held {
	list := []Held{}
	for _, one := range c.wanted {
		if (one.Work == protocol.Paused || one.Work == protocol.Halted) && c.settings.Product(one.ID) != nil {
			list = append(list, Held{one.Name, one.Work})
		}
	}
	for _, p := range c.productLinks {
		if one := p.wanted; one != nil && (one.Work == protocol.Paused || one.Work == protocol.Halted) && p.current() && p.upgrade == nil {
			list = append(list, Held{one.Name, one.Work})
		}
	}
	slices.SortFunc(list, func(a, b Held) int { return strings.Compare(a.Name, b.Name) })
	return list
}

// Agent is one that is here, or that waits to be approved.
type Agent struct {
	Start string `json:"start"`
	// By is the name of the person whose agent it is, and empty for one of the person who runs this computer. Chat and Name are empty then: what someone
	// else talks about is nobody's business here.
	By      string `json:"by"`
	Called  string `json:"called"` // what it is called when CloudReady doesn't say whose agent it is, such as "Claude Code in Shop". By is only a word then
	Chat    string `json:"chat"`
	Name    string `json:"name"`    // of the chat. Empty while nothing was said in it
	Product string `json:"product"` // its name
	// Legacy says that it came over the login of the account, and not over a connection of its product alone.
	Legacy bool           `json:"legacy"`
	Folder string         `json:"folder"`
	State  protocol.State `json:"state"`
	// Kind is which agent it is, for people, such as "Claude Code".
	Kind string `json:"kind"`
	// Working says that a running one does something, and doesn't only listen.
	Working bool `json:"working"`
	// Asks is how many requests wait for the person in the chat, and Yours are those that wait for who runs this computer.
	Asks  int     `json:"asks"`
	Yours []Yours `json:"yours"`
	// Needs is why it can't go on by itself, or empty. When there is more than one reason, it is the one where the person can do the most.
	Needs protocol.Need `json:"needs"`
	// Page says that OpenPage has something to show.
	Page bool `json:"page"`
	// Earlier says that it may do other things than one that starts now, and keeps what it has until Restart. The starting prompt doesn't count: an agent keeps
	// the one that it started with.
	Earlier bool `json:"earlier"`
	// Restarting says that Restart was called for it, and that it isn't back yet.
	Restarting bool `json:"restarting"`
	// Takes says that it takes over from an agent in a terminal.
	Takes bool `json:"takes"`
	// Helpers are other agents that do something for it now, by their names. Each counts as an agent.
	Helpers []string `json:"helpers"`
	// Waits is why it doesn't start yet, when that is for the memory of this computer.
	Waits ram.Waits `json:"waits"`
	// Ended is what of it was ended for its memory lately, as a sentence.
	Ended string `json:"ended"`
	// Proposes is what it wants the person to change in the settings, until that is answered.
	Proposes *Proposal `json:"proposes,omitempty"`
}

func (c *Control) Look() State {
	use := c.config.Memory.State()
	c.mu.Lock()
	defer c.mu.Unlock()
	s := State{Memory: use, Link: c.status, Settings: c.settings, Sandbox: c.sandbox(c.settings), Graphics: c.config.offersGraphics(), Users: c.users(), Held: c.held(), Agents: []Agent{}, Ending: c.ending, Notice: c.notice, Update: c.update, Called: cmp.Or(c.called, c.config.Computer),
		Kinds: c.toldKinds(), Terminals: c.terminals(), Open: c.open(), Worked: map[string]string{}, Moves: c.moved(), Moving: c.moving != nil, Lost: append([]Lost{}, c.lost...)}
	s.Legacy, s.CanPair, s.CanPickPairing = c.legacy, c.pairingAvailable(), c.config.Pick != nil
	s.Pairing, s.Connections, s.Upgrades = c.pairing.review(), c.productAccesses(), c.upgrades()
	for i := range s.Connections {
		p := &s.Connections[i]
		if p.Active && s.ProductAccess == nil {
			s.ProductAccess = p
		}
		if p.Active && (p.Link.State == link.Connected || s.Link.State == link.LoggedOut) {
			s.Link = p.Link
		}
	}
	s.Finding, s.FoundStatus = c.findingNow, c.foundStatus
	s.Have, s.Found = append([]settings.Kind{}, c.kinds...), append([]settings.Kind{}, unlisted(c.finds, c.kinds)...)
	if c.trial != nil {
		one := c.trial.Trial
		s.Trial = &one
	}
	s.NoBrowser = map[protocol.Permission]string{}
	for _, one := range []protocol.Permission{settings.Headless, settings.Debugger} {
		if lacks := c.config.lacksFor(one); lacks != "" {
			s.NoBrowser[one] = lacks
		}
	}
	if c.halfWhy != nil {
		s.HalfMoved = c.halfWhy.Error()
	}
	if c.broken != nil {
		s.Broken = c.broken.Error()
	}
	for _, p := range c.settings.Common() {
		if at, err := filepath.Rel(c.settings.CommonFolder, c.projects.of(p.ID)); err == nil && at != "." && filepath.IsLocal(at) {
			s.Worked[p.ID] = at
		}
	}
	for i, r := range c.refused {
		if r.by != nil && !filter.On(c.settings.Websites, r.name) {
			s.Refused[i] = r.name
		}
	}
	for _, a := range c.live {
		product, called, yours := c.productOf(a), c.calls(a), a.yours()
		for i := range yours {
			yours[i].Product, yours[i].Called = product, called
		}
		one := Agent{
			Start: a.localID(), By: a.by, Called: called, Chat: a.chat, Name: a.name, Kind: a.kind.Name, Product: product, Legacy: a.scope == nil, Folder: settings.Show(a.project), State: a.state,
			Asks: a.asksPerson(), Yours: yours, Needs: a.most(), Working: a.working && a.state == protocol.Running, Page: a.page != nil,
			Restarting: a.due, Takes: a.takes != nil, Helpers: []string{}, Waits: a.memory.waits, Ended: a.lately(),
		}
		for _, h := range a.helpers {
			one.Helpers = append(one.Helpers, h.kind.Name)
		}
		if !a.due {
			one.Earlier = c.earlier(a)
		}
		if a.proposes != nil && !a.proposes.taken && a.ctx.Err() == nil {
			one.Proposes = &a.proposes.Proposal
		}
		s.Agents = append(s.Agents, one)
	}
	return s
}

// earlier says whether an agent may do something else than one that starts now for the same person and product. Only what an agent keeps counts, and only what
// is about this one: the list of websites counts at once, and whether a new chat gets an agent is over for one that has it.
func (c *Control) earlier(one *agent) bool {
	if one.state == protocol.Waiting { // it takes the settings of the moment when it is approved
		return false
	}
	a, b := c.may(one), c.settings // what was taken away from someone else counts already
	if one.by != "" {
		b = b.For(one.whose)
	}
	if a.NeedsLogins() && !slices.Equal(a.Logins, b.Logins) {
		return true
	}
	if one.by == "" && (a.BrowserLocalhost != b.BrowserLocalhost || a.BrowserInternet != b.BrowserInternet) { // the others have no window
		return true
	}
	if a.Permissions.Deploy != protocol.Never && a.ChatLogins != b.ChatLogins {
		return true
	}
	// It may not change files any more, but its sandbox was made when it still could
	if a.Permissions.Edit == protocol.Never && one.settings.Permissions.Edit != protocol.Never {
		return true
	}
	hasBrowser, itsWords := c.browses(one, a)
	if would, words := c.browses(one, b); would != hasBrowser || words != itsWords {
		return true
	}
	a.Permissions.NewChat, b.Permissions.NewChat = "", ""
	if k := settings.KindOf(c.kinds, one.kind.ID); k != nil && (!slices.Equal(k.Command, one.kind.Command) || !slices.Equal(k.Login, one.kind.Login)) {
		return true
	}
	folder, only := c.folderOf(one.product.ID)
	return one.folder != folder || one.only != only || a.Permissions != b.Permissions || a.Sandbox != b.Sandbox || a.Graphics != b.Graphics && c.config.offersGraphics()
}

// Watch gives a channel that closes when Look is different. Get it before you call Look.
func (c *Control) Watch() <-chan struct{} {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.changed
}

func (c *Control) tell() {
	close(c.changed)
	c.changed = make(chan struct{})
}

func (c *Control) sandbox(s settings.Settings) protocol.Sandbox { return c.config.sandbox(s) }
