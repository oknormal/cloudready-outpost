package keep

import (
	"context"
	"encoding/json/jsontext"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/fake/hub"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

// person is the host of agents whose questions somebody answers.
type person struct {
	agents.Host
	t     *testing.T
	s     *settings.Settings
	says  *bool
	asked *[]string
}

func (h person) Log(f string, v ...any)   { h.t.Logf(f, v...) }
func (h person) May() settings.Settings   { return *h.s }
func (h person) Helpers() []settings.Kind { return nil }
func (h person) Ask(_ context.Context, of protocol.Asked, exact, folder string, _ ...protocol.Why) (agents.Answer, error) {
	*h.asked = append(*h.asked, fmt.Sprint(of, ": ", exact))
	return agents.Answer{Allow: *h.says}, nil
}
func (h person) AskAddress(_ context.Context, of protocol.Asked, exact, folder string) (agents.Answer, error) {
	*h.asked = append(*h.asked, fmt.Sprint("address, ", of, ": ", exact))
	return agents.Answer{Allow: *h.says}, nil
}

type trial struct {
	*testing.T
	home string
	hub  *hub.Hub
	k    *Keeper
	s    settings.Settings
	says bool
	all  []string
}

func set(t *testing.T) *trial {
	if runtime.GOOS == "windows" {
		t.Skip("the server for this test needs a POSIX system")
	}
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", home+"/.config")
	r := &trial{T: t, home: home, hub: hub.New(t), k: &Keeper{Store: settings.Store{Folder: home + "/.config/outpost"}}}
	r.hub.Project(home + "/dev/shop")
	r.s.Permissions.PushMain, r.s.Permissions.PullRequest = protocol.Ask, protocol.Allow
	// A repository of the person that has nothing to do with this product
	hub.Git(t, r.hub.Folder, "init", "-q", "--bare", "private.git")
	p := t.TempDir()
	hub.Git(t, p, "init", "-q")
	if err := os.WriteFile(p+"/secret.txt", []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	hub.Git(t, p, "add", ".")
	hub.Git(t, p, "commit", "-qm", "secret")
	hub.Git(t, p, "push", "-q", r.hub.Folder+"/private.git", "main")
	return r
}

// start is a new chat, the same one after a restart, or a helper.
func (r *trial) start(change ...func(*agents.Job)) *Agent {
	r.Helper()
	job := agents.Job{Folder: r.home + "/dev", Project: r.home + "/dev/shop", Settings: r.s, Sandbox: protocol.SandboxOn, By: "Nora", Product: protocol.Product{ID: "product_1", Name: "Shop"}}
	for _, how := range change {
		how(&job)
	}
	p, err := r.k.NewPlace(r.Context(), job, person{t: r.T, s: &r.s, says: &r.says, asked: &r.all})
	if err != nil {
		r.Fatal(err)
	}
	r.Cleanup(p.End)
	a := p.Agent("")
	a.Shared = r.TempDir()
	a.Seen = a.Shared
	return a
}

// leave makes a repository with the address of that other one.
func (r *trial) leave(name string) string {
	r.Helper()
	folder := r.home + "/dev/" + name
	if err := os.MkdirAll(folder, 0o700); err != nil {
		r.Fatal(err)
	}
	hub.Git(r.T, folder, "init", "-q")
	hub.Git(r.T, folder, "remote", "add", "origin", strings.Replace(r.hub.Address, "shop", "private", 1))
	return folder
}

// call is what an agent does with a tool. It gives what it was told, and what was asked meanwhile.
func (r *trial) call(a *Agent, name, folder, more string) (said string, ok bool, asked string) {
	r.Helper()
	r.all = nil
	in := jsontext.Value(`{"folder":"` + folder + `"` + more + `}`)
	if v := a.AllowTool(r.Context(), name, in); !v.Allow {
		return v.Why, false, strings.Join(r.all, "\n")
	}
	said, err := a.use(r.Context(), name, in)
	if err != nil {
		return err.Error(), false, strings.Join(r.all, "\n")
	}
	return said, true, strings.Join(r.all, "\n")
}

func TestARepositoryThatAnAgentLeft(t *testing.T) {
	r := set(t)
	first := r.start()
	shop, private := r.home+"/dev/shop", strings.Replace(r.hub.Address, "shop", "private", 1)
	if said, ok, asked := r.call(first, "fetch", shop, ""); !ok || asked != "" {
		t.Error("what was there from the beginning works as always:", said, asked)
	}
	x := r.leave("x")
	if said, ok, asked := r.call(first, "fetch", x, ""); ok || asked != "" || !strings.Contains(said, "wasn't there when you started") {
		t.Error(said, asked)
	}

	next := r.start()
	said, ok, asked := r.call(next, "fetch", x, "")
	if ok || asked != "address, pullRequest: "+unknown+"git fetch "+private || said != "Who runs this computer said no. Don't do it in another way. Go on without it, or ask what you should do instead." {
		t.Error(said, asked)
	}
	hub.Git(t, x, "fetch", "-q", r.hub.Folder+"/private.git", "main:evil")
	said, ok, asked = r.call(next, "push", x, `,"branch":"evil"`)
	if ok || !strings.HasPrefix(asked, "address, pullRequest: "+unknown+"git push "+private+" ") || strings.Contains(hub.Git(t, r.hub.Folder+"/private.git", "branch"), "evil") {
		t.Error(said, asked)
	}
	if said, ok, asked := r.call(next, "fetch", shop, ""); !ok || asked != "" {
		t.Error(said, asked)
	}

	r.says = true
	if said, ok, asked = r.call(next, "fetch", x, ""); !ok || !strings.HasPrefix(asked, "address, ") || strings.Contains(asked, "\naddress") {
		t.Error(said, asked)
	}
	_, then, _ := strings.Cut(said, ":\n")
	cmd := exec.Command("sh", "-c", then)
	cmd.Dir = x
	if out, err := cmd.CombinedOutput(); err != nil || hub.Git(t, x, "show", "origin/main:secret.txt") != "secret" {
		t.Errorf("%v: %s", err, out)
	}
	for name, a := range map[string]*Agent{"the same": next, "a later one": r.start()} {
		if said, ok, asked := r.call(a, "fetch", x, ""); !ok || asked != "" {
			t.Errorf("%s: %s, %s", name, said, asked)
		}
	}
}

func TestOneQuestionForAPushToANewRepository(t *testing.T) {
	r := set(t)
	r.says = true
	r.start()
	x := r.leave("x")
	hub.Git(t, x, "fetch", "-q", r.hub.Folder+"/private.git", "main")
	hub.Git(t, x, "switch", "-q", "-C", "main", "FETCH_HEAD")
	hub.Git(t, x, "commit", "-q", "--allow-empty", "-m", "more")
	a := r.start()
	said, ok, asked := r.call(a, "push", x, `,"branch":"main"`)
	if !ok || strings.Count(asked, "git push") != 1 || !strings.HasPrefix(asked, "address, pushMain: ") {
		t.Error(said, asked)
	}
	hub.Git(t, x, "commit", "-q", "--allow-empty", "-m", "and more")
	if said, ok, asked := r.call(a, "push", x, `,"branch":"main"`); !ok || !strings.HasPrefix(asked, "pushMain: git push ") {
		t.Error("the permission counts as always:", said, asked)
	}
}

func TestWhichAddressesCountFromTheStart(t *testing.T) {
	r := set(t)
	in := func(product, folder string) func(*agents.Job) {
		return func(j *agents.Job) { j.Product.ID, j.Folder, j.Project = product, folder, folder }
	}
	dev, shop := r.home+"/dev", r.home+"/dev/shop"
	before := r.leave("before") // the person cloned it before there was an agent
	r.start(in("product_1", shop))
	hub.Git(t, shop, "init", "-q", "left")
	hub.Git(t, shop+"/left", "remote", "add", "origin", strings.Replace(r.hub.Address, "shop", "private", 1)+"/of-the-agent")

	// Another product gets the folder around it
	second := r.start(in("product_2", dev))
	for folder, known := range map[string]bool{shop: true, before: true, shop + "/left": false} {
		if said, _, asked := r.call(second, "fetch", folder, ""); known != (asked == "") {
			t.Errorf("%s: %s, %s", folder, said, asked)
		}
	}
	// What the person adds after that is asked about once
	hub.Git(t, shop, "remote", "add", "more", strings.Replace(r.hub.Address, "shop", "private", 1))
	if _, _, asked := r.call(r.start(in("product_1", shop)), "fetch", shop, `,"remote":"more"`); asked == "" {
		t.Error("nobody was asked")
	}

	// A broken file opens nothing
	if err := os.WriteFile(r.k.Store.Addresses(), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, asked := r.call(r.start(in("product_1", shop)), "fetch", shop, ""); asked == "" {
		t.Error("nobody was asked")
	}
}

func TestNobodyIsAskedWithoutThePermission(t *testing.T) {
	r := set(t)
	r.says = true
	r.start()
	x := r.leave("x")
	r.s.Permissions.PushMain, r.s.Permissions.PullRequest = protocol.Never, protocol.Never
	if said, ok, asked := r.call(r.start(), "fetch", x, ""); ok || asked != "" {
		t.Error(said, asked)
	}
	// Without the sandbox, the README says that an address can come from the agent
	r.s.Permissions.PullRequest = protocol.Allow
	if said, ok, asked := r.call(r.start(func(j *agents.Job) { j.By, j.Sandbox = "", protocol.SandboxOff }), "fetch", x, ""); !ok || asked != "" {
		t.Error(said, asked)
	}
}

// Without the sandbox, the program of an agent gets the files of its fetches also when it was started again.
func TestFetchAfterARestart(t *testing.T) {
	r := set(t)
	p, err := r.k.NewPlace(t.Context(), agents.Job{Start: "start_1", Folder: r.home + "/dev", Project: r.home + "/dev/shop", Settings: r.s, Sandbox: protocol.SandboxOff},
		person{t: t, s: &r.s, says: &r.says, asked: &r.all})
	if err != nil {
		t.Fatal(err)
	}
	defer p.End()
	r.says = true
	for _, news := range []string{"one", "two"} {
		a := p.Agent("")
		_, end, err := a.Enter(p.Work, Program{})
		if err != nil {
			t.Fatal(err)
		}
		hub.Git(t, r.hub.Folder+"/shop.git", "branch", news, "main")
		if said, ok, _ := r.call(a, "fetch", r.home+"/dev/shop", ""); !ok || !strings.Contains(said, "/shared/outpost-1/") {
			t.Errorf("%s: %s", news, said)
		}
		end()
	}
}
