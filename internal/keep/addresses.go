package keep

import (
	"context"
	"encoding/json/v2"
	"errors"
	"io/fs"
	"slices"
	"sync"
	"unicode/utf8"

	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/paths"
	"github.com/oknormal/cloudready-outpost/internal/private"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/remote"
)

// Which repositories elsewhere the agents of a product may use with the login of the person. Those that were in its folder before its first agent are from the
// person. Any other address can be from an agent, which left it for the next one. So somebody has to agree to it, once.

// agreed is what counts for one product.
type agreed struct {
	Product string `json:"product"`
	// Folders are those in which its agents worked. Whatever came into them after that can be from an agent.
	Folders   []string `json:"folders"`
	Addresses []string `json:"addresses"` // as remote.Same has them
}

// mostAgreed is how large the file can be. Nobody has that many.
const mostAgreed = 64 << 20

func (k *Keeper) recallAgreed() (all []agreed, err error) {
	data, err := private.Read(k.Store.Addresses(), mostAgreed)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err == nil {
		err = json.Unmarshal(data, &all)
	}
	return all, err
}

func (k *Keeper) keepAgreed(all []agreed) error {
	data, err := json.Marshal(all)
	if err != nil {
		return err
	}
	return private.Write(k.Store.Addresses(), data)
}

// agreement is which addresses one agent can use.
type agreement struct {
	keeper *Keeper
	job    agents.Job
	host   agents.Host
	asking chan struct{} // one question at a time, so that nobody is asked twice about the same
	mu     sync.Mutex
	all    map[string]bool
}

// agree finds out which addresses count for an agent that starts now.
func (k *Keeper) agree(job agents.Job, host agents.Host, there []remote.Address) *agreement {
	a := &agreement{keeper: k, job: job, host: host, asking: make(chan struct{}, 1), all: map[string]bool{}}
	if !a.lasts() {
		for _, one := range there {
			a.all[one.Address] = true
		}
		return a
	}
	k.agreeing.Lock()
	defer k.agreeing.Unlock()
	all, err := k.recallAgreed()
	if err != nil {
		// Nothing says any more what was there first, so all of them are asked about once
		host.Log("It can't be read which repositories agents may use, so you are asked about each again: %v", err)
		all = nil
	}
	i := slices.IndexFunc(all, func(one agreed) bool { return one.Product == job.Product.ID })
	if i < 0 {
		i, all = len(all), append(all, agreed{Product: job.Product.ID})
	}
	known := slices.ContainsFunc(all[i].Folders, func(folder string) bool { return paths.Inside(folder, job.Folder) })
	if !known && err == nil {
		for _, one := range there {
			// Another product can have had agents there before
			first, allowed := true, false
			for _, other := range all {
				if slices.ContainsFunc(other.Folders, func(folder string) bool { return paths.Inside(folder, one.Folder) }) {
					first, allowed = false, allowed || slices.Contains(other.Addresses, one.Address)
				}
			}
			if (first || allowed) && !slices.Contains(all[i].Addresses, one.Address) {
				all[i].Addresses = append(all[i].Addresses, one.Address)
			}
		}
	}
	if !known {
		all[i].Folders = append(slices.DeleteFunc(all[i].Folders, func(folder string) bool { return paths.Inside(job.Folder, folder) }), job.Folder)
		if err := k.keepAgreed(all); err != nil {
			host.Log("It couldn't be saved which repositories agents may use: %v", err)
		}
	}
	for _, address := range all[i].Addresses {
		a.all[address] = true
	}
	return a
}

// lasts says whether it is for a product, and not for a test of an agent.
func (a *agreement) lasts() bool { return a.job.Product.ID != "" && !a.job.Preflight }

const unknown = "# Agents of this product haven't used this repository yet. Allow, and they can from now on, with the Git login of this computer.\n"

func (a *agreement) has(address string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.all[address] && a.lasts() { // another agent of the product can have asked meanwhile
		a.keeper.agreeing.Lock()
		defer a.keeper.agreeing.Unlock()
		all, _ := a.keeper.recallAgreed()
		a.all[address] = slices.ContainsFunc(all, func(one agreed) bool {
			return one.Product == a.job.Product.ID && slices.Contains(one.Addresses, address)
		})
	}
	return a.all[address]
}

// ask is the remote.Agree of an agent. It always goes to who runs the computer, whose login it is.
func (a *agreement) ask(ctx context.Context, address string, use remote.Use) (asked bool, err error) {
	address = remote.Same(address)
	if a.has(address) {
		return false, nil
	}
	select {
	case a.asking <- struct{}{}:
		defer func() { <-a.asking }()
	case <-ctx.Done():
		return false, ctx.Err()
	}
	if a.has(address) {
		return false, nil
	}
	may := a.host.May()
	for _, of := range []protocol.Asked{use.Permission, protocol.AskedPullRequest, protocol.AskedPushMain} {
		if use.Permission = of; may.Of(of) != protocol.Never {
			break
		}
	}
	refused := func(v Verdict) error { return errors.New(v.Why) }
	if may.Of(use.Permission) == protocol.Never {
		return false, refused(notAllowed(a.job, "use a repository that isn't known yet"))
	}
	// A pull request can have a long text. The address is enough then
	exact, all := unknown+use.Exact, true
	if utf8.RuneCountInString(exact) > protocol.MaxExact {
		exact, all = unknown+"git fetch "+address, false
	}
	who := "The person"
	if a.job.By != "" {
		who = runs
	}
	said, err := a.host.AskAddress(ctx, use.Permission, exact, use.Folder)
	if errors.Is(err, agents.ErrNotAllowed) {
		return false, refused(notAllowed(a.job, label(use.Permission)))
	}
	if v := heard(who, said, err); !v.Allow {
		return false, refused(v)
	}
	a.mu.Lock()
	a.all[address] = true
	a.mu.Unlock()
	a.host.Log("Agents of %s can use %s from now on", a.job.Product.Name, address)
	if a.lasts() {
		if err := a.keeper.agreeTo(a.job.Product.ID, address); err != nil {
			a.host.Log("It couldn't be saved which repositories agents may use: %v", err)
		}
	}
	return all, nil
}

func (k *Keeper) agreeTo(product, address string) error {
	k.agreeing.Lock()
	defer k.agreeing.Unlock()
	all, err := k.recallAgreed()
	if err != nil {
		return err
	}
	for i := range all {
		if all[i].Product == product && !slices.Contains(all[i].Addresses, address) {
			all[i].Addresses = append(all[i].Addresses, address)
		}
	}
	return k.keepAgreed(all)
}
