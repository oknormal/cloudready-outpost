package remote

import (
	"context"
	"net/url"
	"slices"
	"strings"

	"github.com/oknormal/cloudready-outpost/internal/protocol"
)

// An agent can leave a repository with an address of its choice for the next one. So that an address was there before the agent started says nothing about who put
// it there. The login of the person is only used for those that somebody agreed to, and nothing is sent to another one before that.

// Use is what an agent needs an address for.
type Use struct {
	Permission protocol.Asked
	Exact      string // what will run
	Folder     string // of the repository
}

// Agree says whether an agent may use an address, and asks who has to say so. An error is a no, for the agent to read. `asked` is that somebody said yes to exactly
// this use just now.
type Agree func(ctx context.Context, address string, use Use) (asked bool, err error)

// Ask sets who is asked about addresses. Without it, all of them can be used.
func (r *Remotes) Ask(agree Agree) { r.agree = agree }

// Address is one of a remote that was there when the agent started, and the folder of its repository.
type Address struct{ Address, Folder string }

// Addresses gives all of them, as Same has them.
func (r *Remotes) Addresses() (all []Address) {
	for _, one := range r.repositories[:r.inFolder] {
		for _, a := range one.remotes {
			for _, address := range []string{a.push, a.fetch} {
				if address != "" {
					all = append(all, Address{Same(address), one.path})
				}
			}
		}
	}
	return all
}

// Same is an address as it is compared with others: without the login for http in it, and without what makes no difference.
func Same(address string) string {
	if u, err := url.Parse(address); err == nil && strings.Contains(address, "://") {
		u.Host = strings.ToLower(u.Host)
		if port := map[string]string{"https": ":443", "http": ":80", "ssh": ":22"}[u.Scheme]; port != "" {
			u.Host = strings.TrimSuffix(u.Host, port)
		}
		if name := u.User.Username(); u.Scheme == "ssh" && name != "" { // which user it is there can decide about the folder
			u.User = url.User(name)
		} else {
			u.User = nil
		}
		return plain(u.String())
	}
	host, path, _ := strings.Cut(address, ":")
	return plain(strings.ToLower(host) + ":" + path)
}

func plain(address string) string {
	return strings.TrimSuffix(strings.TrimRight(address, "/"), ".git")
}

// fits says whether an address is on the server of another one that somebody agreed to, and as safe. That server decides what is where on it.
func fits(address, agreed string) bool {
	to, err := url.Parse(address)
	from, other := url.Parse(agreed)
	if err != nil || other != nil {
		return false
	}
	host := func(u *url.URL) string { return strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.") }
	port := to.Port() == from.Port() || to.Scheme != from.Scheme && slices.Contains([]string{"", "443"}, to.Port())
	return host(to) == host(from) && port && (to.Scheme == "https" || to.Scheme == from.Scheme)
}

// use is a Use before the address is known that it is for.
type use struct {
	permission protocol.Asked
	folder     string
	exact      func(address string) string
	said       string // the Exact that somebody said yes to just now
}

// allow asks about an address, when that is needed.
func (r *Remotes) allow(ctx context.Context, address string, u *use) error {
	if r.agree == nil {
		return nil
	}
	exact := u.exact(shown(address))
	asked, err := r.agree(ctx, address, Use{u.permission, exact, u.folder})
	if asked && err == nil {
		u.said = exact
	}
	return err
}

// saidTo says whether the yes to an address was one to all that an action does.
func (u *use) saidTo(a *Action) bool { return u.said == a.Exact && u.permission == a.Permission }
