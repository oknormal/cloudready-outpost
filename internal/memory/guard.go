package memory

import (
	"cmp"
	"context"
	"os"
	"os/exec"
	"slices"
	"sync"
	"time"
)

// Guard holds all agents of this computer to the limits. A nil one does nothing, and knows nothing.
type Guard struct {
	program string
	read    func() (total, used int64, err error)
	log     func(format string, values ...any)
	every   time.Duration

	door chan struct{} // has room for the one agent that waits for memory, so that they start one after another

	mu      sync.Mutex
	limits  Limits
	own     map[string]int64 // what the person allowed an agent, by its key
	groups  map[string]*group
	total   int64
	free    int64
	control *groups // the one of the kernel, or nil
	lacks   string  // why there is none
	starts  []time.Time
	killed  func(Kill)
	rested  time.Time // nothing is ended by Outpost before
	low     int       // how often in a row there was nearly nothing left
}

// group is one agent with all that it started, and with those that help it.
type group struct {
	key     string
	in      int     // how many programs of an agent are in it
	dir     *folder // the one of the kernel, or nil
	roots   []root
	use     int64
	seen    []process // what ran the last time, for what is gone since
	counted counts
	news    chan string
}

// root is the program that Outpost started, and what it began with.
type root struct {
	pid   int
	pipes pipes
	since time.Time
	parts map[int]string // what ran soon after the start is a part of the agent, where nothing else says that
}

// process is one that runs in a group.
type process struct {
	pid, parent int
	began, name string
	use         int64
	part        bool // of the agent or of Outpost, and not something that the agent runs
	between     bool // only holds the agent
}

// counts are how often the kernel says that there was no room in the group, and that it ended something in it.
type counts struct{ over, ended int64 }

// Why says which limit it was.
type Why string

const (
	Own      Why = "own"      // that of the agent
	All      Why = "all"      // that of all agents
	Computer Why = "computer" // nothing was left on the computer
)

// Kill is something that was ended because of its memory.
type Kill struct {
	Key   string
	What  string // its name, or empty when it came and went too fast
	Use   int64  // the last that it was seen with, or 0
	Limit int64
	Why   Why
	Agent bool // it was the agent itself
}

const (
	// settles is how long a new agent counts with the room that it gets, whatever it uses.
	settles = 20 * time.Second
	// worth is what a command has to use before Outpost ends it. With less, nothing is won.
	worth = 64 * MB
	// rests is how long the memory of something that was ended takes to be free.
	rests = 3 * time.Second
)

// New makes one. Read gives the memory of the computer, and how much of it is in use without what the system only keeps.
func New(program string, read func() (total, used int64, err error)) *Guard {
	return &Guard{program: program, read: read, log: func(string, ...any) {}, every: time.Second, door: make(chan struct{}, 1), own: map[string]int64{}, groups: map[string]*group{}}
}

// Open has to come before the first agent. It makes the group for all of them where that is possible. Killed must not wait for anything.
func (g *Guard) Open(log func(format string, values ...any), killed func(Kill)) {
	if g == nil {
		return
	}
	g.log, g.killed = log, killed
	g.look()
	g.divide()
}

func (g *Guard) divide() {
	made, err := open(g.program)
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.control = made; err != nil {
		g.lacks = err.Error()
		g.log("There is no fixed memory limit for agents here, so Outpost only watches what they use: %v", err)
		return
	}
	g.lacks = ""
	g.log("Agents have a memory group of their own: %s", made.dir)
	g.hold()
}

// Run watches until ctx ends. Nothing of the agents is left then.
func (g *Guard) Run(ctx context.Context) {
	if g == nil {
		return
	}
	tick := time.NewTicker(g.every)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			g.mu.Lock()
			control := g.control
			g.control = nil
			g.mu.Unlock()
			control.close()
			return
		case <-tick.C:
			g.watch()
		}
	}
}

// Set changes the limits. They count at once, also for what runs.
func (g *Guard) Set(l Limits) {
	if g == nil {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.limits = l
	g.hold()
}

// hold gives the kernel all limits as they should be.
func (g *Guard) hold() {
	if g.control != nil {
		g.control.limit(g.limits.All)
	}
	for _, one := range g.groups {
		one.dir.limit(g.each(one.key))
	}
}

// each is the limit of one agent, or 0.
func (g *Guard) each(key string) int64 {
	if !g.limits.On() {
		return 0
	}
	return min(max(g.limits.Each, g.own[key]), g.limits.All)
}

// Enter makes the place for an agent that is about to start. What helps it has the same key.
func (g *Guard) Enter(key string) *Place {
	if g == nil {
		return nil
	}
	g.mu.Lock()
	gone := g.control != nil && g.control.gone()
	g.mu.Unlock()
	if gone { // somebody ended what holds it
		g.divide()
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	one := g.groups[key]
	if one == nil {
		one = &group{key: key, news: make(chan string, 4)}
		g.groups[key] = one
	}
	if one.dir == nil && g.control != nil && one.in == 0 {
		dir, err := g.control.folder()
		if err != nil {
			g.log("An agent has no memory group: %v", err)
		}
		one.dir, one.counted = dir, counts{}
		dir.limit(g.each(key))
	}
	one.in++
	return &Place{guard: g, group: one}
}

// Place is that of one program of an agent.
type Place struct {
	guard *Guard
	group *group
	file  *os.File
	pid   int
	over  sync.Once
}

// Into has the program start in its group, so that nothing of it is ever outside.
func (p *Place) Into(cmd *exec.Cmd) {
	if p == nil || p.group.dir == nil {
		return
	}
	file, err := p.group.dir.into(cmd)
	if err != nil {
		p.guard.log("An agent couldn't start in its memory group: %v", err)
	}
	p.file = file
}

// Started has to come after the start, also when that failed.
func (p *Place) Started(cmd *exec.Cmd) {
	if p == nil {
		return
	}
	if p.file != nil {
		p.file.Close()
	}
	if cmd.Process == nil {
		return
	}
	p.guard.mu.Lock()
	defer p.guard.mu.Unlock()
	p.pid = cmd.Process.Pid
	p.group.roots = append(p.group.roots, root{pid: p.pid, pipes: pipesOf(cmd), since: time.Now(), parts: map[int]string{}})
}

// Left says that the program is over. With the last one, all that is still in the group ends.
func (p *Place) Left() {
	if p == nil {
		return
	}
	p.over.Do(func() {
		p.guard.mu.Lock()
		defer p.guard.mu.Unlock()
		one := p.group
		one.roots = slices.DeleteFunc(one.roots, func(r root) bool {
			if r.pid == p.pid {
				r.pipes.close()
			}
			return r.pid == p.pid
		})
		if one.in--; one.in == 0 {
			go one.dir.remove()
			one.dir, one.use, one.seen = nil, 0, nil
		}
	})
}

// News has what the agent should hear about what was ended.
func (p *Place) News() <-chan string {
	if p == nil {
		return nil
	}
	return p.group.news
}

// Forget is for an agent that is over: what the person allowed it goes with it.
func (g *Guard) Forget(key string) {
	if g == nil {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	delete(g.own, key)
	if one := g.groups[key]; one != nil && one.in == 0 {
		delete(g.groups, key)
	}
}

// ---- Who is there, and what it uses

// look reads the memory of the computer.
func (g *Guard) look() (total, free int64, ok bool) {
	total, used, err := g.read()
	g.mu.Lock()
	defer g.mu.Unlock()
	if err != nil {
		return g.total, g.free, false
	}
	g.total, g.free = total, total-used
	return g.total, g.free, true
}

// watch is one look at all of it.
func (g *Guard) watch() {
	total, free, known := g.look()
	type one struct {
		group *group
		dir   *folder
		roots []root
		now   []process
		use   int64
		count counts
	}
	g.mu.Lock()
	var all []one
	for _, each := range g.groups {
		if each.in > 0 {
			all = append(all, one{group: each, dir: each.dir, roots: slices.Clone(each.roots)})
		}
	}
	control := g.control
	g.hold() // somebody else can have changed them
	g.mu.Unlock()

	over := control.overAll() // before what is counted in each, because that comes first
	processes := lists()
	for i := range all {
		a := &all[i]
		a.now = processes.of(a.dir, a.roots, g.program)
		if a.dir != nil {
			a.use, a.count = a.dir.use(), a.dir.counts()
			a.dir.prefer(a.now)
			continue
		}
		for _, p := range a.now {
			a.use += p.use
		}
	}

	var kills []Kill
	g.mu.Lock()
	sum := int64(0)
	for _, a := range all {
		sum += a.use
		if a.group.in == 0 || a.group.dir != a.dir {
			continue // it ended meanwhile
		}
		if n := a.count.ended - a.group.counted.ended; a.dir != nil && n > 0 {
			why := Computer
			if a.count.over > a.group.counted.over {
				why = Own
			} else if over {
				why = All
			}
			kills = append(kills, g.missing(a.group, a.now, why))
		}
		a.group.use, a.group.seen, a.group.counted = a.use, a.now, a.count
	}
	// What the kernel doesn't do
	if g.limits.On() && known {
		if g.low++; free >= last(total) {
			g.low = 0
		}
		end := func(from []process, of *group, why Why) bool {
			p, found := largest(from)
			if !found || time.Now().Before(g.rested) || !kill(p) {
				return false
			}
			g.rested = time.Now().Add(rests)
			of.seen = slices.DeleteFunc(slices.Clone(of.seen), func(one process) bool { return one.pid == p.pid })
			kills = append(kills, g.kill(of, p, why))
			return true
		}
		done := false
		for _, a := range all {
			if a.dir == nil && a.use > g.each(a.group.key) {
				done = end(a.now, a.group, Own) || done
			}
		}
		if why := Computer; !done && (g.low > 1 || control == nil && sum > g.limits.All) {
			if g.low <= 1 {
				why = All
			}
			// The largest command of all of them
			slices.SortFunc(all, func(a, b one) int {
				x, _ := largest(a.now)
				y, _ := largest(b.now)
				return cmp.Compare(y.use, x.use)
			})
			if len(all) > 0 {
				end(all[0].now, all[0].group, why)
			}
		}
	}
	told := g.killed
	g.mu.Unlock()
	for _, k := range kills {
		if told != nil {
			told(k)
		}
	}
}

// largest is what has to go: the command with the most memory. The agent itself never does.
func largest(all []process) (most process, found bool) {
	for _, p := range all {
		if !p.part && p.use >= worth && p.use > most.use {
			most, found = p, true
		}
	}
	return most, found
}

func (g *Guard) kill(of *group, p process, why Why) Kill {
	k := Kill{Key: of.key, What: p.name, Use: p.use, Limit: g.each(of.key), Why: why, Agent: p.part}
	if why == All {
		k.Limit = g.limits.All
	}
	select {
	case of.news <- k.ForAgent(g.each(of.key) < g.limits.All):
	default: // it has enough to read
	}
	return k
}

// missing finds what the kernel ended: the largest one that was there and isn't any more.
func (g *Guard) missing(of *group, now []process, why Why) Kill {
	var most process
	for _, p := range of.seen {
		if p.use > most.use && !slices.ContainsFunc(now, func(one process) bool { return one.pid == p.pid && one.began == p.began }) {
			most = p
		}
	}
	return g.kill(of, most, why)
}

// Has says whether a process comes from an agent.
func (g *Guard) Has(pid int) bool {
	if g == nil || pid <= 0 {
		return false
	}
	g.mu.Lock()
	control, roots := g.control, []root{}
	for _, one := range g.groups {
		roots = append(roots, one.roots...)
	}
	g.mu.Unlock()
	return control.has(pid) || below(pid, roots)
}

// ---- A new agent, and more memory for one

// Waits is why no new agent starts now, for people.
type Waits string

const (
	WaitsForComputer Waits = "Waits until more memory is free on this computer"
	WaitsForAgents   Waits = "Waits until the other agents use less memory"
)

// Wait comes back when there is room for one more agent. They come in one after another, and each counts from then on with what it may need. Says hears why
// it waits, and nothing when it doesn't any more.
func (g *Guard) Wait(ctx context.Context, says func(Waits)) error {
	if g == nil {
		return nil
	}
	said := Waits("")
	tell := func(why Waits) {
		if why != said {
			said = why
			says(why)
		}
	}
	defer func() { tell("") }()
	for {
		select {
		case g.door <- struct{}{}:
			defer func() { <-g.door }()
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(g.every):
			if why := g.full(); why != "" {
				tell(why)
			}
			continue
		}
		break
	}
	for {
		g.look()
		why := g.full()
		if why == "" {
			g.mu.Lock()
			g.starts = append(g.starts, time.Now())
			g.mu.Unlock()
			return ctx.Err()
		}
		tell(why)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(g.every):
		}
	}
}

// full says why there is no room, or nothing.
func (g *Guard) full() Waits {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.limits.On() || g.total == 0 {
		return ""
	}
	g.starts = slices.DeleteFunc(g.starts, func(at time.Time) bool { return time.Since(at) > settles })
	coming, use, others := int64(len(g.starts)+1)*g.limits.room(), int64(0), len(g.starts)
	for _, one := range g.groups {
		use += one.use
		others += one.in
	}
	switch {
	case g.free < spare(g.total)+coming:
		return WaitsForComputer
	case others > 0 && use+coming > g.limits.All:
		return WaitsForAgents
	}
	return ""
}

// Now is how it is for one agent.
type Now struct {
	Limits
	Limit int64 // of this agent
	Use   int64 // by it and what it started
	Free  int64 // on the computer
	// Most is what the person can allow it: the limit of all, without what the others use, or need to go on.
	Most int64
}

func (g *Guard) Now(key string) Now {
	if g == nil {
		return Now{}
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	n := Now{Limits: g.limits, Limit: g.each(key), Free: g.free, Most: g.limits.All}
	for _, one := range g.groups {
		if one.key == key {
			n.Use = one.use
		} else if one.in > 0 {
			n.Most -= max(one.use, g.limits.room())
		}
	}
	return n
}

// Raise gives an agent more, because the person allowed it. It counts at once, until Forget.
func (g *Guard) Raise(key string, limit int64) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.own[key] = limit
	g.hold()
}

// State is all of it, for people.
type State struct {
	Limits
	Total int64 `json:"total"`
	Use   int64 `json:"use"`
	// Fixed says that the kernel holds the limits. Otherwise Outpost only watches.
	Fixed bool   `json:"fixed"`
	Lacks string `json:"lacks"` // why it isn't
}

func (g *Guard) State() State {
	if g == nil {
		return State{}
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	s := State{Limits: g.limits, Total: g.total, Fixed: g.control != nil, Lacks: g.lacks}
	for _, one := range g.groups {
		s.Use += one.use
	}
	return s
}
