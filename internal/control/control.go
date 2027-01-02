// Package control decides. It takes what CloudReady asks for, looks up the folder and the permissions on this computer, and keeps track of the agents.
//
//	control.go       what a Control has, how it starts and ends, and what the person does to agents
//	state.go         what people see of it
//	connection.go    what CloudReady is told when a connection opens, and what becomes of each message. product_link.go is the same for one product
//	agent.go         one agent. life.go has its way from the start to the end
//	host.go          what a running agent asks for. answers.go has what becomes of the answers, asks.go the same question on the desktop
//	help.go          an agent that does something for another one
//	preferences.go   its model and effort, and how they change while it runs. catalog.go has which there are
//	kinds.go         which agents are installed, and what each can do now. trial.go tests one
//	people.go        what somebody else may do here
//	folder.go        where a product has its folder. projects.go has where its agents start, moves.go moves what is there
//	connect.go       which products this computer is connected to, with pairing.go, products.go, migration.go and login.go
//	memory.go        what is kept for the next start. restart.go starts agents again
//
// All fields of a Control and of its agents are under the one lock, Control.mu. Exported functions can be called without it. Most of the others want it held,
// but not all: look whether a function takes it before you call one.
package control

import (
	"context"
	"fmt"
	"os"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/ask"
	"github.com/oknormal/cloudready-outpost/internal/journal"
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
