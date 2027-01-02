package keep

import (
	"cmp"
	"context"
	"crypto/rand"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/remote"
	"github.com/oknormal/cloudready-outpost/internal/sandbox"
)

// Place is what one agent has for as long as its runner runs it, also when it is started once more after a crash.
type Place struct {
	Work   string // a folder for this agent alone, which goes at the end
	agent  Agent
	keeper *Keeper
}

// NewPlace makes the folder of an agent and looks at its repositories. End has to be called at the end, unless there is an error.
func (k *Keeper) NewPlace(ctx context.Context, job agents.Job, host agents.Host) (_ *Place, err error) {
	// From before a crash. Outpost only runs once at a time, so none of them is in use
	k.cleaned.Do(func() { removed(k.Store.Agents()) })
	p := &Place{Work: filepath.Join(k.Store.Agents(), strings.ToLower(rand.Text()[:8])), keeper: k}
	defer func() {
		if err != nil {
			p.End()
		}
	}()
	if err := os.MkdirAll(filepath.Join(p.Work, "git"), 0o700); err != nil {
		return nil, err
	}
	job, found, err := k.Around(ctx, job)
	if err != nil {
		return nil, err
	}
	remotes, err := remote.Look(ctx, filepath.Join(p.Work, "git"), found)
	if err != nil {
		return nil, err
	}
	for i, why := range remotes.Broken() {
		if i == 10 {
			host.Log("Git doesn't work for the agent in %d more repositories", len(remotes.Broken())-i)
			break
		}
		host.Log("Git doesn't work for the agent in a repository: %v", why)
	}
	if names := remotes.WithLogin(); len(names) > 0 {
		host.Log("There is a login in the address of a remote (%s). Commands of the agent can use it, also to push to main", strings.Join(names, ", "))
	}
	if job.Anywhere() {
		remotes.Everywhere(k.Store.Folder)
	} else {
		remotes.Ask(k.agree(job, host, remotes.Addresses()).ask)
	}
	at := NewProject(job.Project)
	page := k.NewPage(job, host, p.Work, at)
	job.NoBrowser = k.LacksBrowser(job)
	p.agent = Agent{Keeper: k, Job: job, Host: host, Page: page, Browsing: k.NewBrowsing(job, host, p.Work), Found: found, Project: at, Remotes: remotes}
	return p, nil
}

// Agent gives a new one for each start.
func (p *Place) Agent(address string) *Agent {
	a := &Agent{Keeper: p.keeper, Job: p.agent.Job, Host: p.agent.Host, Page: p.agent.Page, Browsing: p.agent.Browsing, Found: p.agent.Found, Project: p.agent.Project, Remotes: p.agent.Remotes}
	a.Job.Address = address
	return a
}

// End leaves nothing of it.
func (p *Place) End() {
	if p.agent.Browsing != nil {
		p.agent.Browsing.End()
	}
	removed(p.Work)
	os.Remove(p.keeper.Store.Agents()) // only when it was the last one
}

func removed(dir string) {
	for range 50 { // what was just ended can hold a file for a moment
		if sandbox.Remove(dir) == nil {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// Tail keeps the end of what a program says about its problems.
type Tail struct {
	mu   sync.Mutex
	data []byte
}

func (t *Tail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.data = append(t.data, p...)
	t.data = t.data[max(0, len(t.data)-2000):]
	return len(p), nil
}

// notes are what the network of the sandbox writes besides, which isn't from the agent.
var notes = regexp.MustCompile(`(?m)^Couldn't get any nameserver address\n?`)

// Text is what was written, without what the sandbox adds.
func (t *Tail) Text() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return strings.TrimSpace(notes.ReplaceAllString(string(t.data), ""))
}

func (t *Tail) String() string { return cmp.Or(t.Text(), "it said nothing") }
