// Package control decides. It takes what CloudReady asks for, looks up the folder and the permissions on this computer, and keeps track of the agents.
package control

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/ask"
	"github.com/oknormal/cloudready-outpost/internal/filter"
	"github.com/oknormal/cloudready-outpost/internal/journal"
	"github.com/oknormal/cloudready-outpost/internal/known"
	"github.com/oknormal/cloudready-outpost/internal/link"
	ram "github.com/oknormal/cloudready-outpost/internal/memory"
	"github.com/oknormal/cloudready-outpost/internal/moves"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
	"github.com/oknormal/cloudready-outpost/internal/terminals"
	"github.com/oknormal/cloudready-outpost/internal/update"
)

// Config is what a Control works with.
type Config struct {
	Version string
	// Computer is its name, and System what it runs.
	Computer string
	System   protocol.System
	// NoSandbox says that this system has none.
	NoSandbox bool
	Store     settings.Store
	Journal   *journal.Journal
	Runner    agents.Runner
	// Look says whether an agent that this computer has can start: a *agents.Failure when its program is gone, or nobody is logged in. It also gives the version,
	// when it knows that. Without it, all are ready until one of them says something else.
	Look func(ctx context.Context, kind settings.Kind) (version string, err error)
	// Find gives known agents that are installed here and not in this list. It starts none. Without it, none are found.
	Find func(has []settings.Kind) []settings.Kind
	// Desktop asks whether a new chat may start. Where it can't, the chat waits for Decide.
	Desktop ask.Person
	Times   link.Times
	// Programs are those that run outside of the sandbox. A folder with one of them in it can't be chosen.
	Programs []string
	// Repositories gives the repositories in a folder, as full paths, or why the folder can't be used. Without it, none are looked for.
	Repositories func(ctx context.Context, folder string) ([]string, error)
	// Together is for Folders.
	Together func(ctx context.Context, folder, path string) ([]string, error)
	// Pick is the folder question of the system.
	Pick Picker
	// Terminals gives what finds agents in terminals that are connected to this server. Without it, none are found, and none can be ended.
	Terminals func(server string) Terminals
	// Machine is this computer, for what it has and how busy it is. Without it, CloudReady hears nothing about that.
	Machine Machine
	// Open shows an address in the browser of the person.
	Open func(address string) error
	// Graphics says whether there is a graphics card, and whether the sandbox closes it, as sandbox.Graphics.
	Graphics func() (there, closes bool)
	// Browser says what the browser lacks that agents would have with settings.Headless or settings.Debugger, or nothing. Without it, there is none here.
	Browser func(preferred protocol.Permission) string
	// Show opens a setting for the person, because they pressed something in CloudReady. It has to come back soon.
	Show func(protocol.Shown)
	// Update has the person asked whether to update Outpost now, or updates it when they agreed already. Without it, this one doesn't update itself.
	// The version is the one that they agreed to.
	Update func(agreed bool, version string)
	// Check looks for a newer version now, and comes back when SetUpdate was told. It installs nothing.
	Check func()
	// Memory holds agents to their limits. Without it there are none.
	Memory *ram.Guard
}

// Control is Outpost while it runs.
type Control struct {
	probes                  chan struct{}
	validations             chan struct{}
	observations            map[string]*observation
	accountCatalogs         map[string]*catalogScope
	awaitingAccountProducts bool
	config                  Config
	out                     *link.Outbox
	screen                  chan struct{} // has room for the one question about an agent of someone else that is on it
	reload                  chan struct{}

	mu       sync.Mutex
	settings settings.Settings // the last ones that could be read
	broken   error             // why they can't be read now
	runner   string            // who runs this computer, as this connection or the last one said. The one that counts is in the settings
	called   string            // what this computer is called in CloudReady
	told     []protocol.ToldProduct
	prompted string // the starting prompt that a CloudReady before Telling was told
	starts   *memory
	// The agents that this computer has, and what is known about each, by its id.
	kinds       []settings.Kind
	doing       map[string]doing
	late        map[string]int // those that couldn't read their login right after the start, and how often looksLater looked since
	versions    map[string]string
	saidKinds   []protocol.Kind // as CloudReady knows them
	relook      chan struct{}   // has room for one
	findingNow  bool
	foundStatus string
	finds       []settings.Kind // installed, and not on the list
	trial       *trying         // the test that the person sees
	testing     chan struct{}   // has room for the one that runs
	projects    *projects
	choosing    bool // a folder is being asked for, in the window
	limiting    bool // and so is the agent limit
	undoing     bool // and so is whether projects move back
	// Projects that move into the folder of their product.
	plan    *planned
	moving  chan struct{}  // not nil while they move, and closes when that is over
	past    []moves.Record // those that can be undone, the last one first
	half    *moves.Record  // one that was only done in part
	halfWhy error          // and why
	shown   time.Time      // when CloudReady opened something here
	// What CloudReady wants this computer to be connected to, and what became of the questions about that.
	wanted      []protocol.ForProduct
	closed      map[string]bool // the question was closed, so it doesn't come up again by itself
	asks        bool            // askOpen is at work
	asked       string          // the product that it asks about now
	askedOthers protocol.Wanted // and what that question says about others
	unask       context.CancelFunc
	live        []*agent // in the order in which they came
	restarts    bool     // restartNext is at work
	lost        []Lost
	// The agents in terminals: what finds them, those that it found last, and the hashes that CloudReady was told.
	finder    Terminals
	found     []terminals.Terminal
	named     []string
	migrating map[string]bool            // those of them that the person asked to migrate here
	blocked   []protocol.BlockedTerminal // those in terminals that wait for something, as CloudReady should know them
	speaks    int                        // the protocol of this connection, or of the last one
	// What this computer has, and how busy CloudReady thinks that it is. That is nil until the first time after a hello.
	parts            protocol.Computer
	usage            *protocol.Usage
	usageAt          time.Time
	link             *link.Link
	linked           string // the credential of the link
	legacy           bool   // a personal login is present
	productLinks     map[string]*productLink
	productBroken    error
	productWork      sync.WaitGroup
	online           context.Context
	pairing          pairing
	migrationOffers  []protocol.MigrationProduct
	migrationLoading bool
	unlink           context.CancelFunc // ends it
	again            chan struct{}      // not nil while someone logs in: "Log in" was pressed once more
	notice           string
	update           update.State
	status           link.Status
	refused          [Refused]refusal
	began            time.Time
	ending           bool
	back             chan struct{}                    // closes when the legacy connection is back
	measuringBack    chan struct{}                    // closes when any connection comes back
	endedBack        map[*productLink][]chan struct{} // agents that finished while waiting for their link to return
	full             []*productLink                   // the connections with a chat that there was no room for, see room
	changed          chan struct{}                    // closes when anything changes that people see
	working          sync.WaitGroup
	life             context.Context // ends when Outpost should
	over             context.CancelFunc
}

// soon is how long a key has to last for an agent that starts now. With less, it gets a new one.
const soon = 30 * time.Second

// seldom is how much time there has to be before CloudReady can open something on this desktop once more.
const seldom = 3 * time.Second

// goodbye is how long the last messages can take when Outpost ends.
const goodbye = 3 * time.Second

func New(config Config) (*Control, error) {
	c := &Control{
		config: config, out: link.NewOutbox(), screen: make(chan struct{}, 1), reload: make(chan struct{}, 1), back: make(chan struct{}), changed: make(chan struct{}),
		status: link.Status{State: link.Connecting}, productLinks: map[string]*productLink{}, measuringBack: make(chan struct{}), endedBack: map[*productLink][]chan struct{}{}, closed: map[string]bool{}, doing: map[string]doing{}, versions: map[string]string{}, relook: make(chan struct{}, 1), testing: make(chan struct{}, 1), parts: protocol.Computer{Graphics: []protocol.Graphics{}},
	}
	c.life, c.over = context.WithCancel(context.Background())
	var err error
	if c.settings, err = config.Store.Load(); err != nil {
		return nil, err
	}
	credential, err := config.Store.Credential()
	c.legacy = err != nil || credential != ""
	if err != nil {
		c.log("%v", err)
	}
	if err = c.readKinds(); err != nil {
		return nil, err
	}
	if c.starts, err = recall(config.Store.Starts()); err != nil {
		c.log("The list of starts was broken, so this one is new: %v", err)
	}
	if c.projects, err = recallProjects(config.Store.Projects()); err != nil {
		c.log("The list of projects was broken, so this one is new: %v", err)
	}
	c.recover(context.Background()) // before any agent starts. When it can't, that is in State.HalfMoved
	return c, nil
}

// mounting is how long after the start of Outpost a disk can still come.
const mounting = 5 * time.Minute

// Run connects and works until ctx ends. Its agents have stopped then.
func (c *Control) Run(ctx context.Context) {
	c.began = time.Now()
	c.log("Outpost %s runs", c.config.Version)
	c.sweep()
	unguarded := c.guard()
	sweepTemp(os.TempDir())
	c.working.Go(func() { c.look(c.life) })
	c.working.Go(c.dailyCatalogs)
	online, leave := context.WithCancel(context.WithoutCancel(ctx))
	defer leave()
	measured := c.measure(online)
	c.mu.Lock()
	c.online = online
	c.syncProductLinks()
	c.restoreMigrations()
	c.mu.Unlock()
	over := make(chan struct{})
	go func() {
		defer close(over)
		c.stay(online)
	}()
	<-ctx.Done()
	c.mu.Lock()
	c.ending = true
	for _, a := range c.live {
		a.cut = a.ctx.Err() == nil
	}
	c.tell()
	c.mu.Unlock()
	c.over()
	c.StopAll()
	c.working.Wait()
	unguarded()
	c.drainConnections(online)
	leave()
	<-over
	<-measured
	c.productWork.Wait()
	c.log("Outpost ended")
}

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

func (c *Control) now() settings.Settings {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.settings
}

// Reload reads the settings and the credential again, after something in them was changed on this computer.
func (c *Control) Reload() {
	c.mu.Lock()
	defer c.mu.Unlock()
	before, had := c.settings, c.kinds
	c.read()
	if !reflect.DeepEqual(had, c.kinds) {
		signal(c.relook)
	}
	credential, err := c.config.Store.Credential()
	c.legacy = err != nil || credential != ""
	refresh := c.broken != nil || !reflect.DeepEqual(before, c.settings) && !onlyTold(before, c.settings)
	for _, p := range c.productLinks {
		if p.line == nil {
			continue
		}
		if refresh || p.status.State == link.Pausing { // the person wants it to try again now
			p.line.Renew()
		} else {
			p.tellProducts()
			p.tellKinds(c.toldKinds())
		}
	}
	if c.link == nil && c.status.State == link.LoggedOut && credential != "" { // so that nobody who looks now takes the new login for none
		c.status = link.Status{State: link.Connecting}
	}
	c.tell()
	if c.link != nil {
		if err == nil && credential != c.linked {
			c.unlink()
		} else if c.status.State == link.Connected && c.speaks >= protocol.Sharing && c.broken == nil && onlyTold(before, c.settings) {
			c.tellProducts()
			c.tellPrompt()
			c.tellKinds()
		} else if c.status.State == link.Connected && c.speaks >= protocol.Naming && c.broken == nil && reflect.DeepEqual(before, c.settings) && !reflect.DeepEqual(had, c.kinds) {
			c.tellKinds()
		} else {
			c.link.Renew()
		}
		return
	}
	select {
	case c.reload <- struct{}{}:
	default:
	}
}

// read takes the settings from the file. When it is broken, no agent starts, and the last ones stay for what is shown.
func (c *Control) read() {
	found, err := c.config.Store.Load()
	c.broken = err
	if err != nil {
		c.log("%v", err)
		return
	}
	if c.broken = c.readKinds(); c.broken != nil {
		c.log("%v", c.broken)
		return
	}
	c.settings = found
	c.limitMemory()
	c.syncProductLinks()
	c.stopOthers()
	c.askAgain()
	c.lookAgain()
}

// stripBody drops everything from the body flag of a gh pr or gh issue command to the end, because shell quoting and heredocs can hide any characters inside.
func stripBody(s string) string {
	type tok struct {
		start, end int
		raw        string
	}
	nextTok := func(i int) (tok, int, bool) {
		for i < len(s) && (s[i] == ' ' || s[i] == '\t' || s[i] == '\r') {
			i++
		}
		if i >= len(s) {
			return tok{}, i, false
		}
		start := i
		if s[i] == '\n' || s[i] == ';' || s[i] == '|' || s[i] == '&' || s[i] == '(' || s[i] == ')' {
			if i+1 < len(s) && (s[i] == '|' || s[i] == '&') && s[i+1] == s[i] {
				return tok{start, i + 2, s[i : i+2]}, i + 2, true
			}
			return tok{start, i + 1, s[i : i+1]}, i + 1, true
		}
		quote := byte(0)
		for i < len(s) {
			ch := s[i]
			if quote != 0 {
				if quote == '"' && ch == '\\' && i+1 < len(s) {
					i += 2
					continue
				}
				if quote == '\'' && ch == '\'' {
					quote = 0
				} else if quote == '"' && ch == '"' {
					quote = 0
				}
				i++
				continue
			}
			if ch == ' ' || ch == '\t' || ch == '\r' || ch == '\n' || ch == ';' || ch == '|' || ch == '&' || ch == '(' || ch == ')' {
				break
			}
			if ch == '\\' && i+1 < len(s) {
				i += 2
				continue
			}
			if ch == '\'' || ch == '"' {
				quote = ch
			}
			i++
		}
		return tok{start, i, s[start:i]}, i, true
	}
	// unquote removes shell quotes and backslashes so forms like "pr", --bo'dy', and --body\= match cleanly.
	unquote := func(raw string) string {
		var b strings.Builder
		b.Grow(len(raw))
		quote := byte(0)
		for i := 0; i < len(raw); i++ {
			ch := raw[i]
			if quote == '\'' {
				if ch == '\'' {
					quote = 0
					continue
				}
				b.WriteByte(ch)
				continue
			}
			if quote == '"' {
				if ch == '"' {
					quote = 0
					continue
				}
				if ch == '\\' && i+1 < len(raw) {
					i++
					b.WriteByte(raw[i])
					continue
				}
				b.WriteByte(ch)
				continue
			}
			if ch == '$' && i+1 < len(raw) && raw[i+1] == '\'' {
				i++
				quote = '\''
				continue
			}
			if ch == '\'' || ch == '"' {
				quote = ch
				continue
			}
			if ch == '\\' && i+1 < len(raw) {
				i++
				b.WriteByte(raw[i])
				continue
			}
			b.WriteByte(ch)
		}
		return b.String()
	}
	bodyCut := func(t tok) int {
		flag := unquote(t.raw)
		for _, long := range []string{"--body-file", "--body"} {
			if flag == long {
				return t.end
			}
			if strings.HasPrefix(flag, long+"=") {
				if eq := strings.IndexByte(t.raw, '='); eq >= 0 {
					return t.start + eq + 1
				}
				return t.end
			}
		}
		if strings.HasPrefix(flag, "-") && !strings.HasPrefix(flag, "--") && len(flag) > 1 {
			for j := 1; j < len(flag); j++ {
				ch := flag[j]
				if ch == 'b' || ch == 'F' {
					if j+1 < len(flag) && t.start+j+1 < t.end {
						return t.start + j + 1
					}
					return t.end
				}
				// Stop at short flags that take a value so "-tFix bug" is not cut at the 'b' inside the title.
				if !strings.ContainsRune("dfrwe", rune(ch)) {
					break
				}
			}
		}
		return -1
	}
	isGh := func(raw string) bool {
		raw = unquote(raw)
		if i := strings.LastIndexAny(raw, `/\`); i >= 0 {
			raw = raw[i+1:]
		}
		raw = strings.TrimSuffix(raw, ".exe")
		return raw == "gh"
	}
	sep := func(raw string) bool {
		return raw == "\n" || raw == ";" || raw == "|" || raw == "&" || raw == "||" || raw == "&&" || raw == "(" || raw == ")"
	}
	i := 0
	for {
		t, next, ok := nextTok(i)
		if !ok {
			return s
		}
		i = next
		if len(t.raw) >= 2 && (t.raw[0] == '\'' || t.raw[0] == '"') && t.raw[len(t.raw)-1] == t.raw[0] && strings.Contains(t.raw, "gh") {
			inner := t.raw[1 : len(t.raw)-1]
			if cut := stripBody(inner); cut != inner {
				return s[:t.start+1] + cut
			}
			continue
		}
		if !isGh(t.raw) {
			continue
		}
		// Skip global gh flags (such as -R/--repo/--hostname and their values) before pr/issue.
		for {
			nt, after, ok := nextTok(i)
			if !ok || sep(nt.raw) {
				i = after
				t = tok{}
				break
			}
			flag := unquote(nt.raw)
			if flag == "-R" || flag == "--repo" || flag == "--hostname" {
				_, after, _ = nextTok(after)
				i = after
				continue
			}
			if strings.HasPrefix(flag, "-") && flag != "-" && flag != "--" {
				i = after
				continue
			}
			t, i = nt, after
			break
		}
		if sub := unquote(t.raw); sub != "pr" && sub != "issue" {
			continue
		}
		for {
			nt, after, ok := nextTok(i)
			if !ok {
				return s
			}
			i = after
			if sep(nt.raw) {
				break
			}
			if cut := bodyCut(nt); cut >= 0 {
				return s[:cut] + "…"
			}
		}
	}
}

func (c *Control) log(format string, values ...any) {
	c.config.Journal.Write("%s", stripBody(fmt.Sprintf(format, values...)))
}

// Log is for the connection.
func (c *Control) Log(format string, values ...any) { c.log(format, values...) }

// saved is for when a file can't be written. The program goes on: what is in memory is still right.
func (c *Control) saved(err error) {
	if err != nil {
		c.log("The list of starts couldn't be saved: %v", err)
	}
}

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
	// Browser is what CloudReady hears about the browser of agents, and NoBrowser what is in the way of settings.Headless and settings.Debugger, if anything is.
	Browser   protocol.AgentBrowser          `json:"browser"`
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
	Since  time.Time      `json:"since"`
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
	// Permissions that it has. They can be others than those of now, because one of the runner keeps those that it started with.
	Permissions protocol.Permissions `json:"permissions"`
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
	s.Browser, s.NoBrowser = c.config.agentBrowser(c.settings), map[protocol.Permission]string{}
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
			Start: a.localID(), By: a.by, Called: called, Chat: a.chat, Name: a.name, Kind: a.kind.Name, Product: product, Legacy: a.scope == nil, Folder: settings.Show(a.project), State: a.state, Since: a.since,
			Asks: a.asksPerson(), Yours: yours, Needs: a.most(), Permissions: c.may(a).Permissions, Working: a.working && a.state == protocol.Running, Page: a.page != nil,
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

// ---- What the person does

// Decide is the answer to "Start an agent for a new chat?". It says whether that chat still waited for one.
func (c *Control) Decide(start string, yes bool) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	a := c.find(start)
	return a != nil && a.decide(yes)
}

// Change changes the settings on behalf of the person at this computer. It counts for agents that start afterwards, and with Restart also for the others.
func (c *Control) Change(what string, change func(*settings.Settings) error) error {
	if _, err := c.config.Store.Change(change); err != nil {
		c.log("The settings couldn't be changed: %v", err)
		return err
	}
	c.log("Changed the settings: %s", what)
	c.Reload()
	return nil
}

// Set is Change for what has a name.
func (c *Control) Set(where string, all ...settings.Wanted) error {
	said := ""
	for _, one := range all {
		said += one.String() + ", "
	}
	return c.Change(said+where, func(s *settings.Settings) error { return s.Make(all, c.sandbox) })
}

// OpenPage shows the page of an agent, also when the person closed it before.
func (c *Control) OpenPage(start string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	a := c.find(start)
	if a == nil || a.page == nil {
		return
	}
	open, who := a.page, a.who()
	c.working.Go(func() { // it can take a while
		if err := open(); err != nil {
			c.log("The page of %s couldn't be opened: %v", who, err)
		}
	})
}

// AddWebsite puts one of State.Refused on the list. It counts at once, also for agents that run.
func (c *Control) AddWebsite(name string) error {
	if shown := c.Look().Refused; name == "" || !slices.Contains(shown[:], name) {
		return fmt.Errorf("%q wasn't refused", name)
	}
	return c.Change("the website "+name+" was added, in the window", func(s *settings.Settings) error {
		_, err := s.AddWebsite(name)
		return err
	})
}

// StopAgent stops one.
func (c *Control) StopAgent(start string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if a := c.find(start); a != nil {
		c.log("Stopping %s", a.about())
		a.stop()
	}
}

// StopAll stops all that are here now, and gives them.
func (c *Control) StopAll() []*agent {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, a := range c.live {
		a.stop()
	}
	return slices.Clone(c.live)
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
		} else {
			scope.called = m.Name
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

// ---- Agents

// agent is one that is here. Its fields are under the lock of the Control.
type agent struct {
	launchedRun   string
	endedRuns     map[string]protocol.Runtime
	policy        *protocol.Policy
	role          protocol.Role
	runtime       *protocol.Runtime
	generation    int64
	policyRequest string
	catalog       []agents.ModelInfo
	policyRead    bool
	refreshes     map[string]chan *protocol.Policy
	apply         *policyApply
	replaces      string

	scope             *productLink
	start, chat, name string
	kind              settings.Kind
	by                string // the name of whose agent it is, or empty for one of the runner. chat and name are empty then
	whose             string // the id of that person, which is what their permissions go by
	product           protocol.Product
	folder            string              // all that it can open
	only              bool                // that is only for this product
	project           string              // where it works, in folder
	inside            bool                // it is at work there, and doesn't only wait
	settings          settings.Settings   // that it started with. See may for what counts
	prompt            string              // what who runs this computer wrote for all agents, as this one gets it. Only in memory
	browser           protocol.ForBrowser // what it may use a browser for, and what who runs this computer wrote about that. Only in memory
	logins            []string            // for deploying, that a command of it can get
	state             protocol.State
	since             time.Time // CloudReady asked for it
	key               string
	until             time.Time     // when the key is over, by the clock on the wall
	newKey            chan struct{} // closes when the key comes that was asked for
	asks              []*request
	answered          map[string]bool // what the runner said here, for an answer of CloudReady that comes too late
	needs             []*need
	places            chan struct{} // for what it asks at once
	decided           chan bool
	reconnected       chan struct{}
	watchedReconnect  bool
	interrupted       chan struct{} // the person sent it a message to read now
	notified          chan struct{} // or any other one
	working           bool
	left              bool                // something runs that it left in the background
	page              func() error        // shows its page, when it has one
	takes             *terminals.Terminal // the agent in a terminal that it takes over from
	closing           bool                // that one is being ended
	session           string              // the one that its program is in, to go on with it
	end               context.CancelFunc  // ends its program, and not the agent
	due               bool                // it is to be started again, or that is going on
	anew              bool                // its program has to end for that, or did, and the next one hasn't begun
	back              chan struct{}       // closes when it is there again
	ctx               context.Context
	stop              context.CancelFunc
	cut               bool // it only stops because Outpost ends: nobody had stopped it before
	gone              chan struct{}
	helpers           []*helper // that do something for it now
	memory            memories
	proposes          *proposal // for the settings, while it waits for the person
	came              *proposal // one that is over, until the agent heard what came of it
	nos               int       // how often the person said no to one since the last yes
	noUntil           time.Time // it can't propose anything before that
}

// Refused is how many websites are kept that were refused.
const Refused = 8

// longestWebsite is how long one of them can be. It is never cut, because the start of a name says nothing about whose it is.
const longestWebsite = 60

type refusal struct {
	name string
	by   *agent
}

// request is something that the person has to decide in the chat.
type request struct {
	message protocol.AskPerson
	answer  chan agents.Answer
	over    chan error // it doesn't wait any more, because the permissions changed. With nil, it has to be asked anew
	since   time.Time
	logins  []string // by name, when it is about these. See agents.Host.AskLogins
	runner  bool     // who runs the computer answers it, whatever the settings say
}

// need is why an agent can't go on by itself.
type need struct {
	message protocol.Needs
	choice  chan protocol.Choice // only for a Safeguard. It closes when CloudReady can't ask that
}

func (n *need) cant() {
	if n.choice != nil {
		close(n.choice)
		n.choice = nil
	}
}

// needKinds is how many Needs an agent can have that don't take a place: one of each kind but Safeguard.
const needKinds = 3

// most is the need where the person can do the most.
func (a *agent) most() protocol.Need {
	for _, kind := range []protocol.Need{protocol.Safeguard, protocol.Unknown, protocol.TurnFailed, protocol.UsageLimit} {
		if slices.ContainsFunc(a.needs, func(n *need) bool { return n.message.Kind == kind }) {
			return kind
		}
	}
	return ""
}

// productOf is the name of its product now. It can have another one since the agent started.
func (c *Control) productOf(a *agent) string {
	if p := c.settings.Product(a.product.ID); p != nil {
		return c.settings.NameOf(*p)
	}
	return a.product.Name
}

// calls is Agent.Called. With more than one of the same kind for a product, it says since when that one is there.
func (c *Control) calls(a *agent) string {
	if !a.unnamed() {
		return ""
	}
	name, at := a.kind.Name+" in "+c.productOf(a), ""
	for _, other := range c.live {
		if other == a || !other.unnamed() || other.product.ID != a.product.ID || other.kind.Name != a.kind.Name {
			continue
		}
		if at == "" {
			at = "15:04"
		}
		if other.since.Format("Jan 2 15:04") == a.since.Format("Jan 2 15:04") {
			at = "15:04:05"
		}
	}
	if at == "" {
		return name
	}
	if a.since.Format("Jan 2") != time.Now().Format("Jan 2") {
		at = "Jan 2, " + at
	}
	return name + since + a.since.Format(at)
}

const since = ", since "

// inSentence is a name of calls in the middle of a sentence.
func inSentence(name string) string {
	if strings.Contains(name, since) {
		return name + ","
	}
	return name
}

// unnamed says that CloudReady doesn't tell whose agent it is, which it never does on a connection of one product.
func (a *agent) unnamed() bool { return a.by != "" && a.whose == a.start }

func (a *agent) about() string {
	which := ""
	if a.kind.ID != protocol.ClaudeCode {
		which = " (" + a.kind.ID + ")"
	}
	return fmt.Sprintf("%s%s about %s, in %s", theAgent(a.by, a.whose, a.start, a.chat), which, a.product.Name, settings.Show(a.project))
}

// who is the chat of an agent, or whose it is.
func (a *agent) who() string {
	if a.unnamed() {
		return "agent " + a.start
	}
	if a.by != "" {
		return Whose(a.by)
	}
	return "chat " + a.chat
}

// called is the same at the start of a line.
func (a *agent) called() string {
	if a.unnamed() {
		return "Agent " + a.start
	}
	if a.by != "" {
		return Whose(a.by)
	}
	return "Chat " + a.chat
}

func theAgent(by, whose, start, chat string) string {
	if by != "" && whose == start {
		return "the agent " + start
	}
	if by != "" {
		return Whose(by)
	}
	return "the agent for chat " + chat
}

// Whose is how an agent of someone else is called everywhere: only its person knows what its chat is about.
func Whose(by string) string { return by + "'s agent" }

func (a *agent) take(key string, lasts int) {
	a.key, a.until = key, time.Now().Round(0).Add(time.Duration(lasts)*time.Millisecond)
}

// decide only counts the first answer.
func (a *agent) decide(yes bool) bool {
	if a.state != protocol.Waiting {
		return false
	}
	select {
	case a.decided <- yes:
		return true
	default:
		return false
	}
}

func (a *agent) localID() string {
	if a.scope != nil {
		return "scope:" + a.scope.id() + ":" + a.scope.record.Computer + ":" + a.start
	}
	return a.start
}

func (c *Control) find(start string) *agent {
	if i := slices.IndexFunc(c.live, func(a *agent) bool { return a.localID() == start }); i >= 0 {
		return c.live[i]
	}
	return nil
}

func (c *Control) findOn(scope *productLink, start string) *agent {
	if i := slices.IndexFunc(c.live, func(a *agent) bool { return a.scope == scope && a.start == start }); i >= 0 {
		return c.live[i]
	}
	return nil
}

// begin is a Start: from here on it is decided on this computer what happens.
func (c *Control) begin(scope *productLink, m protocol.Start) {
	if c.ending {
		return // CloudReady says it again when Outpost is back
	}
	if scope != nil && (!scope.current() || m.Product.ID != scope.id() || m.By.ID == "" ||
		m.By.Name == "" || m.By.ID == scope.runner || m.Own || m.Takes != "") {
		c.log("Refused a start outside the product connection's scope")
		return
	}
	out, starts := c.connectionState(scope)
	if a := c.findOn(scope, m.Start); a != nil {
		if a.state == protocol.Waiting {
			a.take(m.Key, m.Lasts)
			c.prompt(a, m)
		}
		out.Put(protocol.Agent(a.told()))
		return
	}
	if known := starts.find(m.Start); known != nil {
		out.Put(protocol.Agent(known.AgentState))
		return
	}
	if scope == nil {
		if pending := c.productLinks[m.Product.ID]; pending != nil && pending.handingOff() &&
			!slices.Contains(c.settings.Leaving, m.Product.ID) {
			pending.upgrade.hold(m)
			return
		}
	}
	c.suits()
	// Whose agent it is goes by who runs this computer, and not by what the message calls it. A CloudReady before Sharing only has agents of that person
	own := scope == nil && (m.By.ID == "" || m.By.ID == c.settings.Runner || c.settings.Runner == "" && m.By.ID == c.runner)
	agree, by, whose := own == m.Own, "", ""
	if !own || !agree {
		by, whose, m.Chat, m.Name = m.By.Name, m.By.ID, "", ""
	}
	who, about := theAgent(by, whose, m.Start, m.Chat), ""
	if m.Takes != "" {
		about = ", to take over from an agent in a terminal"
		delete(c.migrating, m.Takes) // that is what came of it. When it fails, the person can press it again
	}
	signal(c.relook)
	c.log("CloudReady asked for %s about %s%s", who, m.Product.Name, about)
	kind, cant := c.kindFor(m.Agent, by, whose)
	if kind.ID != protocol.ClaudeCode {
		who += " (" + kind.ID + ")"
	}
	var permission protocol.Asked
	refuse := func(reason protocol.Reason, why string) {
		c.log("Didn't start %s: %s", who, why)
		state := protocol.AgentState{Start: m.Start, State: protocol.Failed, Reason: reason, Agent: kind.ID, Permission: permission}
		c.saved(starts.set(m.Product.ID, state))
		out.Put(protocol.Agent(state))
	}
	if !agree {
		refuse(protocol.NotShared, "CloudReady and this computer don't agree about who runs it. Log out and in again")
		return
	}
	folder, only, failure := c.place(scope, m.Product, by)
	if failure == nil && cant != nil {
		failure, permission = cant, cant.Permission
	}
	project, takes := folder, (*terminals.Terminal)(nil)
	if failure == nil && m.Takes != "" {
		for _, t := range c.movable() {
			if t.Hash == m.Takes {
				project, takes = takesOverIn(folder, t.Folder), &t
			}
		}
	}
	switch {
	case failure != nil:
		refuse(failure.Reason, failure.Err.Error())
		return
	case m.Takes != "" && takes == nil:
		refuse(protocol.Other, "the agent in a terminal that it should take over from isn't here")
		return
	case slices.ContainsFunc(c.live, func(a *agent) bool { return a.scope == scope && by == "" && a.by == "" && a.chat == m.Chat }):
		refuse(protocol.Other, "it has one already")
		return
	case c.count() >= c.settings.AgentLimit:
		if !slices.Contains(c.full, scope) {
			c.full = append(c.full, scope)
		}
		refuse(protocol.TooMany, fmt.Sprintf("there are %d already", c.count()))
		return
	}
	c.lost = slices.DeleteFunc(c.lost, func(l Lost) bool { return by == "" && l.Chat == m.Chat })
	a := &agent{
		scope: scope, policy: m.Policy, role: m.Role, start: m.Start, chat: m.Chat, name: m.Name, kind: kind, by: by, whose: whose, product: m.Product, folder: folder, only: only, project: project, takes: takes, settings: c.settingsFor(scope, by, whose),
		state: protocol.Starting, since: time.Now(), decided: make(chan bool, 1), gone: make(chan struct{}),
		reconnected: make(chan struct{}), interrupted: make(chan struct{}, 1), notified: make(chan struct{}, 1), places: make(chan struct{}, protocol.MaxAsks-needKinds),
	}
	if a.role == "" {
		a.role = protocol.ChatRole
	}
	c.prompt(a, m)
	if a.settings.Permissions.NewChat != protocol.Allow {
		a.state = protocol.Waiting
	}
	a.take(m.Key, m.Lasts)
	a.ctx, a.stop = context.WithCancel(context.Background())
	// Before anything starts: otherwise the same start could come again after a crash, and start a second agent.
	if err := starts.set(a.product.ID, a.told()); err != nil {
		a.stop()
		refuse(protocol.Other, fmt.Sprintf("it can't be remembered: %v", err))
		return
	}
	c.live = append(c.live, a)
	out.Put(protocol.Agent(a.told()))
	c.tell()
	c.working.Go(func() { c.run(a) })
}

// suits reads the settings, so that a change by hand counts too.
func (c *Control) suits() {
	c.read()
	c.tell()
}

// place gives the folder of the agents of a product, and whether it is only for that. Without a failure, an agent can start there: for the runner, or with
// `by` for someone else. Call suits before it.
func (c *Control) place(scope *productLink, product protocol.Product, by string) (string, bool, *agents.Failure) {
	if c.broken != nil {
		return "", false, &agents.Failure{Reason: protocol.Other, Err: errors.New("the settings are broken")}
	}
	if slices.Contains(c.settings.Leaving, product.ID) {
		return "", false, &agents.Failure{Reason: protocol.NotShared, Err: errors.New("the operator disconnected this product")}
	}
	if scope == nil && c.activeProduct(product.ID) {
		return "", false, &agents.Failure{Reason: protocol.NotShared, Err: errors.New("the product has a scoped connection")}
	}
	if by != "" {
		if err := c.sharedFor(scope, product.ID); err != nil {
			return "", false, &agents.Failure{Reason: protocol.NotShared, Err: err}
		}
	}
	folder, only := c.folderOf(product.ID)
	if folder == "" {
		return "", false, &agents.Failure{Reason: protocol.NoFolder,
			Err: fmt.Errorf("no folder is chosen for %s on this computer. Run \"outpost connect\"", product.Name)}
	}
	if err := c.halfMoved(folder); err != nil {
		return "", false, &agents.Failure{Reason: protocol.Other, Err: err}
	}
	if err := c.leads(product.ID, folder); err != nil && !errors.Is(err, fs.ErrNotExist) { // see there for one that is gone
		return "", false, &agents.Failure{Reason: protocol.FolderGone, Err: err}
	}
	return folder, only, nil
}

// run is the life of an agent, from the approval to the end.
func (c *Control) run(a *agent) {
	defer close(a.gone)
	defer a.stop()
	state, reason, permission := protocol.Stopped, protocol.Reason(""), protocol.Asked("")
	err := c.still(a, false)
	if err == nil {
		err = c.approved(a)
	}
	for err == nil {
		if err = c.still(a, true); err != nil {
			break
		}
		if err = c.work(a); c.restarted(a) {
			err = nil
			continue
		}
		if err == nil {
			err = &agents.Failure{Reason: protocol.Crashed, Err: errors.New("it ended by itself")}
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	var failure *agents.Failure
	switch {
	case a.ctx.Err() != nil:
		if a.cut {
			state = protocol.CutOff
		}
		c.log("Stopped %s", a.about())
	case errors.Is(err, errDeclined):
		state = protocol.Declined
		c.log("Declined on this computer: %s", a.about())
	default:
		state, reason = protocol.Failed, protocol.Other
		if errors.As(err, &failure) {
			reason, permission = failure.Reason, failure.Permission
			c.came(a, failure)
		}
		c.log("Failed: %s. %v", a.about(), err)
		if a.due && a.back != nil {
			c.lose(a, reason)
		}
	}
	for _, q := range a.asks {
		c.sendFor(a, protocol.Withdraw{Request: q.message.Request})
	}
	a.asks = nil
	for _, n := range slices.Clone(a.needs) {
		c.drop(a, n)
	}
	if a.watchedReconnect {
		switch {
		case a.scope == nil && c.status.State != link.Connected:
			c.endedBack[nil] = append(c.endedBack[nil], a.reconnected)
		case a.scope != nil && a.scope.current() && a.scope.status.State != link.Connected:
			c.endedBack[a.scope] = append(c.endedBack[a.scope], a.reconnected)
		}
	}
	if c.speaksFor(a) >= protocol.Preferences && a.runtime != nil && (a.runtime.State == "verified" || a.runtime.State == "waiting" || a.runtime.State == "paused") {
		m := *a.runtime
		m.State = "ended"
		m.Detail = "This agent has ended"
		c.sendFor(a, m)
	}
	c.forgetMemory(a)
	c.live = slices.DeleteFunc(c.live, func(one *agent) bool { return one == a })
	for i, r := range c.refused {
		if r.by == a {
			c.refused[i] = refusal{}
		}
	}
	last := protocol.AgentState{Start: a.start, State: state, Reason: reason, Agent: a.kind.ID, Permission: permission}
	c.saveFor(a, last)
	message := protocol.Agent(last)
	if _, err := protocol.Write(message, protocol.Version); err != nil { // a reason that a Runner made up
		c.log("%v", err)
		last.Reason, last.Permission = protocol.Other, ""
		c.saveFor(a, last)
		message = protocol.Agent(last)
	}
	c.sendFor(a, message)
	c.tellRoom()
	c.tell()
}

// tellRoom has CloudReady look again for chats that there was no room for, which it does whenever it hears the kinds. By itself it only does that after an agent of
// the same connection, and not after a helper or an agent of another product.
func (c *Control) tellRoom() {
	if c.ending || c.count() >= c.settings.AgentLimit {
		return
	}
	for _, scope := range c.full { // without a connection, it looks after the next hello
		if scope == nil && c.status.State == link.Connected && c.speaks >= protocol.Naming {
			c.out.Put(protocol.Kinds{Kinds: c.saidKinds})
		}
		if scope != nil && scope.status.State == link.Connected {
			scope.out.Put(protocol.Kinds{Kinds: scope.kinds})
		}
	}
	c.full = nil
}

var errDeclined = errors.New("the person said no")

// approved waits for the person when new chats are set to Ask. Only a yes goes on.
func (c *Control) approved(a *agent) error {
	if err := c.arrives(a); err != nil {
		return err
	}
	if a.settings.Permissions.NewChat == protocol.Allow {
		return nil
	}
	c.log("Waiting to be approved on this computer: %s", a.about())
	c.mu.Lock()
	question := Agent{By: a.by, Called: c.calls(a), Product: a.product.Name, Folder: settings.Show(a.project), Takes: a.takes != nil}.Question()
	question.ID = a.localID()
	c.mu.Unlock()
	asking, answered := context.WithCancel(a.ctx)
	defer answered() // takes the question away when it was answered in another place
	show := func(ctx context.Context, q ask.Question, answered func(yes bool)) { c.once(ctx, q, answered) }
	if a.by != "" {
		show = c.onScreen
	}
	go show(asking, question, func(yes bool) {
		c.mu.Lock()
		defer c.mu.Unlock()
		if a.ctx.Err() == nil {
			a.decide(yes)
		}
	})
	select {
	case <-a.ctx.Done():
		return a.ctx.Err()
	case yes := <-a.decided:
		if !yes {
			return errDeclined
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	// The person can have changed something while the chat waited. That counts, because the agent only starts now.
	if err := c.placed(a); err != nil {
		return err
	}
	if c.speaksFor(a) >= protocol.Preferences {
		// The start snapshot predates local approval. The provider's first
		// refresh must obtain the current saved policy before launching.
		a.policyRead = true
	}
	a.state = protocol.Starting
	c.saveFor(a, a.told())
	c.sendFor(a, protocol.Agent(a.told()))
	c.tell()
	return nil
}

// Question is what the person is asked before this one starts, when new chats are set to Ask.
func (a Agent) Question() ask.Question {
	q := ask.Question{Title: "Start an agent for a new chat?", Text: fmt.Sprintf("%s, in %s", a.Product, a.Folder), Yes: "Start", No: "Not now"}
	if a.By != "" && a.Called == "" {
		q.Title = fmt.Sprintf("Start an agent for %s?", a.By)
	}
	if a.Takes {
		q.Title, q.Yes = "Take over the agent in a terminal?", "Take over"
		q.Text += "\nThe one in the terminal ends when the new one is ready."
	}
	return q
}

// once shows a question until it is answered, here or in another place. When it is closed, it still waits in the window of Outpost. The error says that the
// desktop can't show it.
func (c *Control) once(ctx context.Context, q ask.Question, answered func(yes bool)) (cant error) {
	shown, closeIt := context.WithCancel(ctx)
	over := make(chan struct{})
	go func() {
		defer close(over)
		q.Listed = true // see view.Agent.Questions
		answer, err := c.config.Desktop.Ask(shown, q)
		if err != nil && shown.Err() == nil {
			c.log("The question can't be shown on the desktop: %v. Run \"outpost approve\" to answer it", err)
			cant = err
		}
		if err == nil && answer != ask.None {
			answered(answer == ask.Yes)
		}
	}()
	select {
	case <-ctx.Done():
	case <-over:
	}
	closeIt()
	<-over
	return cant
}

func there(folder string) error {
	if info, err := os.Stat(folder); err != nil || !info.IsDir() {
		return &agents.Failure{Reason: protocol.FolderGone, Err: fmt.Errorf("%s isn't there any more", settings.Show(folder))}
	}
	return nil
}

// arrives is there for an agent that comes back after the computer was started: its disk can be mounted later than Outpost starts.
func (c *Control) arrives(a *agent) error {
	err := there(a.folder)
	if err == nil {
		return nil
	}
	c.mu.Lock()
	_, starts := c.connectionState(a.scope)
	before := slices.ContainsFunc(starts.all, func(s start) bool { return s.Product == a.product.ID && s.State == protocol.CutOff })
	c.mu.Unlock()
	if left := mounting - time.Since(c.began); before && left > 0 {
		c.log("Waiting for the folder of %s: %v", a.about(), err)
		for over := time.After(left); err != nil; err = there(a.folder) {
			select {
			case <-a.ctx.Done():
				return a.ctx.Err()
			case <-over:
				return err
			case <-time.After(2 * time.Second):
			}
		}
	}
	return err
}

// work runs the program of an agent.
func (c *Control) work(a *agent) error {
	c.mu.Lock()
	again := a.anew
	a.anew = false
	if again { // everything is as for one that starts now
		if err := c.placed(a); err != nil {
			c.mu.Unlock()
			return err
		}
	}
	ctx, end := context.WithCancel(a.ctx)
	defer end()
	a.end = end
	h := host{c: c, a: a, ctx: ctx}
	c.mu.Unlock()
	if err := c.room(ctx, a); err != nil {
		return err
	}
	if err := c.ready(ctx, a); err != nil {
		return err
	}
	c.mu.Lock()
	address, left := c.address(a), time.Until(a.until)
	c.mu.Unlock()
	if left < soon || again { // it was approved late, or its key is used up
		var err error
		if address, err = h.NewKey(ctx); err != nil {
			return err
		}
	}
	if err := there(a.folder); err != nil {
		return err
	}
	c.mu.Lock() // the folders can have changed by now
	moved, shared := c.leads(a.product.ID, a.folder), error(nil)
	if a.by != "" {
		shared = c.sharedFor(a.scope, a.product.ID)
	}
	c.mu.Unlock()
	if shared != nil {
		return &agents.Failure{Reason: protocol.NotShared, Err: shared}
	}
	if moved != nil {
		return &agents.Failure{Reason: protocol.FolderGone, Err: moved}
	}
	c.mu.Lock()
	at, worked := a.project, a.session != ""
	c.mu.Unlock()
	project, gone := within(a.folder, at)
	switch {
	case worked && gone == nil: // it goes on where it was, and not where another agent of the product went
	case a.takes == nil:
		project = c.startsIn(ctx, a.folder, a.product)
	default:
		project = takesOverIn(a.folder, a.takes.Folder) // again, because the folders can have changed by now
	}
	c.mu.Lock()
	a.project = project
	job := agents.Job{
		Start: a.start, Kind: a.kind, By: a.by, Product: a.product, Name: a.name, Address: address, Folder: a.folder, Only: a.only, Project: project, Settings: a.settings,
		Sandbox: c.sandbox(a.settings), Resume: a.session, Browser: a.browser, Protect: known.Runs(c.kinds),
		Policy: a.policy, Role: a.role, Request: a.policyRequest,
		NewRun: h.nextRun, Report: h.runtime, Refresh: h.refreshPolicy, Models: h.models,
	}
	job.Settings.Prompt = a.prompt // the one that it started with, also after a restart
	c.tell()
	c.mu.Unlock()
	job = c.config.withLogins(job, a.about(), c.log)
	c.mu.Lock()
	a.logins = job.Logins
	c.mu.Unlock()
	c.log("Starting %s", a.about())
	err := c.config.Runner.Run(ctx, job, h)
	if err != nil && ctx.Err() == nil {
		c.mu.Lock()
		if c.speaksFor(a) >= protocol.Preferences && a.runtime != nil && a.runtime.State == "waiting" {
			r := *a.runtime
			r.State = "failed"
			r.Detail = "The client could not verify this launch; update the client or choose another model"
			a.runtime = &r
			c.sendFor(a, r)
		}
		c.mu.Unlock()
	}
	return err
}

func (c *Control) address(a *agent) string { return a.settings.Server + "/mcp/" + a.key }

// end is a Stop.
func (c *Control) end(scope *productLink, start string) {
	if a := c.findOn(scope, start); a != nil {
		c.log("CloudReady asked to stop %s", a.about())
		a.stop() // it says so when it has stopped
		return
	}
	state := protocol.AgentState{Start: start, State: protocol.Stopped, Agent: protocol.ClaudeCode} // nobody knows which it was
	out, starts := c.connectionState(scope)
	if known := starts.find(start); known != nil {
		state = known.AgentState
	}
	out.Put(protocol.Agent(state))
}

func (c *Control) key(scope *productLink, m protocol.Key) {
	if a := c.findOn(scope, m.Start); a != nil && a.newKey != nil {
		a.take(m.Key, m.Lasts)
		close(a.newKey)
		a.newKey = nil
	}
}

func (c *Control) answer(scope *productLink, m protocol.Answer) {
	for _, a := range c.live {
		if a.scope != scope {
			continue
		}
		for i, q := range a.asks {
			if q.message.Request != m.Request {
				continue
			}
			if q.message.To == protocol.ToRunner && m.Allow {
				if scope != nil && !scope.canApprove(m.By) {
					return
				}
				if scope == nil {
					if pending := c.productLinks[a.product.ID]; pending != nil && pending.handingOff() {
						return
					}
				}
			}
			// An answer of CloudReady only opens a login when that is allowed, and when it could show which one
			logins := !c.loginsClosed(a) && (q.logins == nil || len(q.message.Logins) > 0 && c.speaksFor(a) >= protocol.Sharing)
			c.answers(a, i, agents.Answer{Allow: m.Allow, Logins: m.Allow && logins}, "")
			return
		}
		if counts, here := a.answered[m.Request]; here && c.speaksFor(a) >= protocol.Sharing {
			c.log("The answer to %s came too late: it was answered on this computer", m.Request)
			c.sendFor(a, protocol.Answered{Request: m.Request, Allow: counts})
			return
		}
	}
}

// answers passes on what somebody said. It counts once.
func (c *Control) answers(a *agent, i int, answer agents.Answer, where string) {
	q := a.asks[i]
	a.asks = slices.Delete(a.asks, i, i+1)
	said := "no"
	if answer.Allow {
		said = "yes, once"
	}
	c.log("The answer for %s to %s (%s)%s: %s", a.who(), q.message.Request, q.message.Permission, where, said)
	q.answer <- answer
	c.applyIfSafe(a)
	c.tell()
}

// choose is what the person chose. It only counts for a Safeguard that waits for it, so only once.
func (c *Control) choose(scope *productLink, m protocol.Choose) {
	for _, a := range c.live {
		if a.scope != scope {
			continue
		}
		for _, n := range a.needs {
			if n.message.Request != m.Request || n.choice == nil {
				continue
			}
			c.log("The choice for %s to %s: %s", a.who(), m.Request, m.Choice)
			a.needs = slices.DeleteFunc(a.needs, func(one *need) bool { return one == n })
			n.choice <- m.Choice
			c.applyIfSafe(a)
			c.tell()
			return
		}
	}
	c.log("Ignored a choice for %s, which doesn't wait for one", m.Request)
}

// raise tells CloudReady about a need. One that doesn't know them isn't told.
func (c *Control) raise(a *agent, n *need) {
	a.needs = append(a.needs, n)
	if c.speaksFor(a) >= protocol.Needing {
		c.sendFor(a, n.message)
	}
	c.log("%s needs the person, as %s: %s", a.called(), n.message.Request, n.message.Kind)
	c.tell()
}

// drop takes it back, if it is still there.
func (c *Control) drop(a *agent, n *need) {
	i := slices.Index(a.needs, n)
	if i < 0 {
		return
	}
	a.needs = slices.Delete(a.needs, i, i+1)
	c.applyIfSafe(a)
	if c.speaksFor(a) >= protocol.Needing {
		c.sendFor(a, protocol.Withdraw{Request: n.message.Request})
	}
	c.tell()
}

// ---- What an agent needs

// host is for one program of an agent.
type host struct {
	c   *Control
	a   *agent
	ctx context.Context // ends with the program, and with the agent
	as  settings.Kind   // the one that asks, when that is a helper of the agent
}

// Project is where the agent says that it works now.
func (h host) Project(folder string) error {
	h.c.mu.Lock()
	in, anywhere, elsewhere := h.a.folder, agents.Job{By: h.a.by, Sandbox: h.c.sandbox(h.a.settings)}.Anywhere(), false
	h.c.mu.Unlock()
	found, err := within(in, folder) // the disk can be slow
	if err != nil && anywhere {
		if real, wrong := within(folder, folder); wrong == nil {
			found, err, elsewhere = real, nil, true
		}
	}
	if err != nil {
		return err
	}
	h.c.mu.Lock()
	defer h.c.mu.Unlock()
	if err := h.ctx.Err(); err != nil {
		return err
	}
	if h.a.project != found {
		h.a.project = found
		h.c.log("%s works in %s now", h.a.called(), settings.Show(found))
		h.c.tell()
	}
	if elsewhere { // the next agent starts in the folder of its product
		return nil
	}
	if err := h.c.projects.set(h.a.product.ID, found); err != nil {
		h.c.log("The list of projects couldn't be saved: %v", err)
	}
	return nil
}

func (h host) Log(format string, values ...any) {
	h.c.log("%s: %s", h.a.called(), fmt.Sprintf(format, values...))
}

func (h host) Running(session string) {
	h.c.mu.Lock()
	defer h.c.mu.Unlock()
	if h.ctx.Err() != nil {
		return
	}
	h.a.session = session
	if h.c.doing[h.a.kind.ID].state != "" && h.c.stateOf(h.a.kind.ID) != protocol.AtLimit { // so it could start
		h.c.is(h.a.kind.ID, doing{})
	}
	if h.a.back != nil {
		close(h.a.back)
		h.a.back, h.a.due = nil, false
		h.c.log("Restarted %s", h.a.about())
		h.c.tell()
		h.c.applyIfSafe(h.a)
	}
	if h.a.state != protocol.Starting {
		return
	}
	h.a.state = protocol.Running
	h.c.saveFor(h.a, h.a.told())
	h.c.sendFor(h.a, protocol.Agent(h.a.told()))
	h.c.log("Started %s", h.a.about())
	h.c.tell()
}

func (h host) Working(working bool) {
	h.c.mu.Lock()
	defer h.c.mu.Unlock()
	if h.a.working != working {
		h.a.working = working
		h.c.tell()
	}
	h.c.applyIfSafe(h.a)
}

func (h host) Left(runs bool) {
	h.c.mu.Lock()
	defer h.c.mu.Unlock()
	if h.a.left != runs {
		h.a.left = runs
		h.c.tell()
	}
	h.c.applyIfSafe(h.a)
}

func (h host) May() settings.Settings {
	h.c.mu.Lock()
	defer h.c.mu.Unlock()
	return h.c.may(h.a)
}

func (h host) Page(open func() error) {
	h.c.mu.Lock()
	defer h.c.mu.Unlock()
	before := h.a.page != nil
	h.a.page = open
	if before != (open != nil) {
		h.c.tell()
	}
}

// Refused takes a free place. When there is none, the name is only in the log, and "outpost websites --add" adds it. That of an agent of someone else also is:
// nobody should open a website for all agents because somebody else wanted it.
func (h host) Refused(website string) {
	if entry, err := filter.Entry(website); err != nil || entry != website || strings.Contains(website, "*") || len(website) > longestWebsite {
		return
	}
	h.c.mu.Lock()
	defer h.c.mu.Unlock()
	free := -1
	for i, r := range h.c.refused {
		if r.name == website {
			return
		}
		if free < 0 && (r.by == nil || filter.On(h.c.settings.Websites, r.name)) {
			free = i
		}
	}
	if free < 0 || h.ctx.Err() != nil || h.a.by != "" {
		return
	}
	h.c.refused[free] = refusal{website, h.a}
	h.c.tell()
}

func (h host) Ask(ctx context.Context, permission protocol.Asked, exact, folder string, why ...protocol.Why) (agents.Answer, error) {
	if len(why) == 0 { // it is only asked when that is set to Ask
		why = []protocol.Why{{Permission: permission}}
	}
	return h.ask(ctx, permission, nil, false, exact, folder, why)
}

func (h host) AskAddress(ctx context.Context, permission protocol.Asked, exact, folder string) (agents.Answer, error) {
	// No permission is why it is asked, and the exact text says what it is about
	return h.ask(ctx, permission, nil, true, exact, folder, []protocol.Why{})
}

func (h host) AskLogins(ctx context.Context, names []string, exact, folder string, why ...protocol.Why) (agents.Answer, error) {
	h.c.mu.Lock()
	closed, speaks := h.c.loginsClosed(h.a), h.c.speaksFor(h.a)
	h.c.mu.Unlock()
	if closed && h.a.by == "" {
		return agents.Answer{}, agents.ErrLoginsClosed
	}
	if speaks != 0 && speaks < protocol.Sharing {
		return agents.Answer{}, agents.ErrCantAsk
	}
	return h.ask(ctx, protocol.AskedDeploy, names, true, exact, folder, why)
}

// loginsClosed says that an answer of CloudReady opens no logins. What the agent started with counts, unless it is stricter now.
func (c *Control) loginsClosed(a *agent) bool {
	return a.settings.ChatLogins == protocol.Never || c.settings.ChatLogins == protocol.Never
}

// afterNo is how long a question without a yes keeps its place. All others of this connection wait behind what one agent asks.
const afterNo = time.Minute

// ask has names when the question is about these logins, and not about those that are open for deploying. With `runner`, who runs the computer always answers.
func (h host) ask(ctx context.Context, permission protocol.Asked, names []string, runner bool, exact, folder string, why []protocol.Why) (said agents.Answer, err error) {
	var none agents.Answer
	if len([]rune(exact)) > protocol.MaxExact {
		return none, agents.ErrTooLong
	}
	// What is too much for CloudReady would hold up all else that this computer has to say
	select {
	case h.a.places <- struct{}{}:
		defer func() {
			free := func() { <-h.a.places }
			if err == nil && !said.Allow || ctx.Err() != nil { // a command can ask in a loop, and take each question back or not care about the no
				time.AfterFunc(afterNo, free)
			} else {
				free()
			}
		}()
	case <-ctx.Done():
		return none, ctx.Err()
	case <-h.ctx.Done():
		return none, h.ctx.Err()
	}
	for {
		said, again, err := h.askOnce(ctx, permission, names, runner, exact, folder, fitting(why, exact))
		if !again {
			return said, err
		}
	}
}

// askOnce is one question. It has to be asked `again` when somebody else is to be asked by now.
func (h host) askOnce(ctx context.Context, permission protocol.Asked, names []string, runner bool, exact, folder string, why []protocol.Why) (said agents.Answer, again bool, err error) {
	q := &request{
		message: protocol.AskPerson{
			Request: "request_" + strings.ToLower(rand.Text()), Start: h.a.start, Permission: permission, Exact: exact, Folder: settings.Show(folder), Logins: []string{}, Why: why, Agent: h.as.ID,
		},
		answer: make(chan agents.Answer, 1), over: make(chan error, 1), since: time.Now(), logins: names, runner: runner,
	}
	h.c.mu.Lock()
	if err := h.ctx.Err(); err != nil {
		h.c.mu.Unlock()
		return said, false, err
	}
	if h.c.neverMay(h.a, q) {
		h.c.mu.Unlock()
		return said, false, agents.ErrNotAllowed
	}
	q.message.To = h.c.asksWho(h.a, q)
	if permission == protocol.AskedDeploy && h.a.settings.ChatLogins != protocol.Never { // otherwise an answer from there opens none
		q.message.Logins = settings.Kinds(h.a.logins)
	}
	if names != nil {
		if q.message.Logins = names; h.c.loginsClosed(h.a) {
			q.message.Logins = []string{}
		}
	}
	if _, err := protocol.Write(q.message, protocol.Version); err != nil {
		h.c.mu.Unlock()
		return said, false, err
	}
	h.a.asks = append(h.a.asks, q)
	h.c.sendFor(h.a, q.message)
	of := string(permission)
	if names != nil {
		of += " with the login for " + strings.Join(names, " and ")
	}
	h.c.log("Asked for %s, as %s (%s): %s", h.a.who(), q.message.Request, of, exact)
	h.c.tell()
	h.c.mu.Unlock()
	if q.message.To == protocol.ToRunner {
		asking, over := context.WithCancel(ctx)
		defer over() // takes the question away, wherever it was answered
		defer context.AfterFunc(h.ctx, over)()
		go h.c.askRunner(asking, h.a, q)
	}

	select {
	case said := <-q.answer:
		return said, false, nil
	case err := <-q.over:
		return said, err == nil, err
	case <-ctx.Done():
		err = ctx.Err()
	case <-h.ctx.Done():
		err = h.ctx.Err()
	}
	h.c.mu.Lock()
	defer h.c.mu.Unlock()
	if i := slices.Index(h.a.asks, q); i >= 0 {
		h.a.asks = slices.Delete(h.a.asks, i, i+1)
		h.c.applyIfSafe(h.a)
		h.c.sendFor(h.a, protocol.Withdraw{Request: q.message.Request})
		h.c.tell()
	}
	return said, false, err
}

func (h host) Choose(ctx context.Context) (protocol.Choice, error) {
	select {
	case h.a.places <- struct{}{}:
		defer func() { <-h.a.places }()
	case <-ctx.Done():
		return "", ctx.Err()
	case <-h.ctx.Done():
		return "", h.ctx.Err()
	}
	choice := make(chan protocol.Choice, 1)
	n := h.need(protocol.Safeguard, choice)
	h.c.mu.Lock()
	if err := h.ctx.Err(); err != nil {
		h.c.mu.Unlock()
		return "", err
	}
	if h.c.speaksFor(h.a) != 0 && h.c.speaksFor(h.a) < protocol.Needing {
		h.c.mu.Unlock()
		return "", agents.ErrCantAsk
	}
	h.c.raise(h.a, n)
	h.c.mu.Unlock()

	err := agents.ErrCantAsk
	select {
	case chosen, ok := <-choice:
		if ok {
			return chosen, nil
		}
	case <-ctx.Done():
		err = ctx.Err()
	case <-h.ctx.Done():
		err = h.ctx.Err()
	}
	h.c.mu.Lock()
	defer h.c.mu.Unlock()
	h.c.drop(h.a, n)
	return "", err
}

func (h host) Needs(kind protocol.Need, resets time.Time, says ...string) (over func()) {
	n := h.need(kind, nil)
	n.message.Says = protocol.OneLine(strings.Join(says, " "), protocol.MaxSays)
	if !resets.IsZero() && kind == protocol.UsageLimit {
		n.message.Resets = moment(resets)
	}
	h.c.mu.Lock()
	defer h.c.mu.Unlock()
	if h.ctx.Err() == nil {
		h.c.raise(h.a, n)
		if kind == protocol.UsageLimit {
			h.c.limited(h.a.kind.ID, resets)
		}
	}
	return func() {
		h.c.mu.Lock()
		defer h.c.mu.Unlock()
		if slices.Contains(h.a.needs, n) && kind == protocol.UsageLimit && h.ctx.Err() == nil { // it goes on. One that was only stopped says nothing about the limit
			h.c.is(h.a.kind.ID, doing{})
		}
		h.c.drop(h.a, n)
	}
}

func (h host) need(kind protocol.Need, choice chan protocol.Choice) *need {
	return &need{protocol.Needs{Request: "request_" + strings.ToLower(rand.Text()), Start: h.a.start, Kind: kind}, choice}
}

func (h host) NewKey(ctx context.Context) (string, error) {
	h.c.mu.Lock()
	if h.a.newKey == nil {
		h.a.newKey = make(chan struct{})
		h.c.sendFor(h.a, protocol.NewKey{Start: h.a.start})
	}
	came := h.a.newKey
	h.c.mu.Unlock()
	select {
	case <-came:
	case <-ctx.Done():
		return "", ctx.Err()
	case <-h.ctx.Done():
		return "", h.ctx.Err()
	}
	h.c.mu.Lock()
	defer h.c.mu.Unlock()
	return h.c.address(h.a), nil
}

func (h host) Reconnected() <-chan struct{} {
	h.c.mu.Lock()
	defer h.c.mu.Unlock()
	h.a.watchedReconnect = true
	return h.a.reconnected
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

func (h host) Interrupted() <-chan struct{} { return h.a.interrupted }

func (h host) Notified() <-chan struct{} { return h.a.notified }

func (h host) Wake() {
	h.c.mu.Lock()
	defer h.c.mu.Unlock()
	if h.c.speaksFor(h.a) >= protocol.Waking {
		h.c.sendFor(h.a, protocol.Wake{Start: h.a.start})
	}
}

// signal leaves something in a channel with room for one. When there is something already, nobody has looked at it yet.
func signal(in chan<- struct{}) {
	select {
	case in <- struct{}{}:
	default:
	}
}
