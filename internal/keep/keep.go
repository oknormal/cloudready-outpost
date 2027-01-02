// Package keep holds an agent to what the person allowed, whichever agent it is: the folder and the sandbox that it is in, what it may do, the tools that
// Outpost gives it, and what it is told about all that. A runner, such as internal/claude, starts its agent with it and talks to it.
//
//	keep.go          what an agent has, and what the agents of this computer share
//	place.go         what stays when it is started once more
//	box.go           its folder and its sandbox
//	decide.go        answers what it wants to do
//	gate.go          what its shells and git ask in the sandbox, whether the agent asks or not
//	logins.go        opens a login of the computer for one command
//	deploy.go        the relay for deployment refs, whose writes need both deploy and push to main
//	tools.go         the tools that it gets from Outpost, for pushing and pull requests
//	page.go          one more, which shows a page to the person
//	browsing.go      two more, for a browser of its own
//	project.go       another one, with which it says what it works on
//	help.go          the tool with which it asks another agent of this computer
//	docker.go        its Docker
//	memory.go        asks for more memory than it has
//	instructions.go  what it is told
package keep

import (
	"sync"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/filter"
	"github.com/oknormal/cloudready-outpost/internal/memory"
	"github.com/oknormal/cloudready-outpost/internal/remote"
	"github.com/oknormal/cloudready-outpost/internal/repositories"
	"github.com/oknormal/cloudready-outpost/internal/sandbox"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

// Own is the name of the tools of Outpost.
const Own = "outpost"

// Keeper is what the agents of this computer share. There is one, for all runners.
type Keeper struct {
	Store settings.Store
	// Screen gives the variables with which a program finds the screen, for the window with a page. Without it there is no such window.
	Screen func() []string
	// Self is this program, unless a test sets it.
	Self string
	// Rests is how long an agent doesn't use its browser before another one gets it.
	Rests time.Duration
	// Mine is for tests, which can't make something that belongs to someone else. It says whether a folder belongs to the person.
	Mine func(string) bool
	// Waiting is for tests: how long a call of AskAgent or ProposeSettings takes at most.
	Waiting time.Duration
	// Memory holds agents to their limits. Without it there are none.
	Memory *memory.Guard

	docker   dockers
	cleaned  sync.Once
	agreeing sync.Mutex // for the file with the addresses that somebody agreed to
	// Browsers are those that they have now.
	Browsers InUse
}

// Agent is what one agent has from its start on. A runner that starts its agent once more after a crash makes another one, with the same Page, Browsing,
// Project and Remotes.
type Agent struct {
	Keeper   *Keeper
	Job      agents.Job
	Host     agents.Host
	Page     *Page     // nil when it can't show one
	Browsing *Browsing // nil when it has no browser
	Found    repositories.Found
	Project  *Project
	Remotes  *remote.Remotes
	Box      sandbox.Box      // nil without a sandbox
	Direct   bool             // CloudReady is on this computer, and its port open in the box
	Filters  []*filter.Filter // the ways out of the box, when it isn't open
	// Where files for the agent go, and how that folder is called for the agent.
	Shared, Seen string
	deployEnv    []string
	// HelperStarting is called when a valid request starts a separate agent.
	HelperStarting func()

	mu      sync.Mutex
	files   int
	granted []string      // what the next call of a tool may do
	yeses   []yes         // what may come to the gate once
	entered chan struct{} // closed when Box is there, for the gate
	owns    []string      // the files that it has in the box and its commands don't
	handed  []string
	// The agent uses PowerShell: it has no other shell, or it ran its last command with it
	powershell bool
	place      *memory.Place
	closing    []func() // ends what Enter and Start made, in this order
	// What other agents do for it, by the id with which it waits for that. alone says that it ends.
	helps  map[string]*helping
	alone  bool
	helped sync.WaitGroup
}

// UsesPowerShell says which shell the agent ran its last command with, which is how it gets commands from Outpost.
func (a *Agent) UsesPowerShell(does bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.powershell = does
}

func (k *Keeper) mine(folder string) bool {
	if k.Mine != nil {
		return k.Mine(folder)
	}
	return repositories.Mine(folder)
}
