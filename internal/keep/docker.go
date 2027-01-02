package keep

import (
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/docker"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/sandbox"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

// dockers is what the agents share of their Dockers: the programs, and the images of each product.
type dockers struct {
	mu      sync.Mutex
	users   map[string]int // How many agents each product has now
	cleaned time.Time
	store   docker.Store
	fetch   *docker.Fetcher
}

// Uses is called for as long as an agent of a product runs: see use.
func (k *Keeper) Uses(product string) (end func()) { return k.docker.use(k.Store, product) }

// use is called for as long as an agent of a product runs. Before the first one, and once a day when there always is one, what nobody uses any more is deleted.
func (d *dockers) use(store settings.Store, product string) (end func()) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.store = docker.Store{Folder: store.Docker()}
	if d.fetch == nil {
		d.fetch = &docker.Fetcher{Folder: d.store.Programs()}
	}
	if d.users == nil {
		d.users = map[string]int{}
	}
	if (len(d.users) == 0 || time.Since(d.cleaned) > 24*time.Hour) && !d.fetch.Busy() {
		d.store.Clean(slices.Collect(maps.Keys(d.users))...)
		d.cleaned = time.Now()
	}
	d.users[product]++
	return func() {
		d.mu.Lock()
		defer d.mu.Unlock()
		if d.users[product]--; d.users[product] == 0 {
			delete(d.users, product)
		}
	}
}

// of gives the Docker of an agent, or nil on a system where there is none.
func (d *dockers) of(job agents.Job) (*sandbox.Docker, error) {
	if !docker.Supported() {
		return nil, nil
	}
	images, err := d.store.Of(job.Product.ID)
	if err != nil {
		return nil, err
	}
	push := docker.Never
	switch job.Settings.Permissions.Deploy {
	case protocol.Allow:
		push = docker.Always
	case protocol.Ask:
		push = docker.AskedFirst
	}
	return &sandbox.Docker{Programs: d.store.Programs(), Images: images, Fetch: d.fetch, Push: push}, nil
}
