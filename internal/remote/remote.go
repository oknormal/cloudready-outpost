// Package remote pushes, fetches, and makes pull requests for an agent, with the login of the person. The sandbox hides that login from the agent.
//
// All of it runs outside of the sandbox, so nothing that an agent wrote may have a say in it. A repository can name programs that git then starts. So
// git never runs in the folder of the agent here. It works in a repository of its own, and only takes commits from a copy of the one in the folder, see
// copy.go.
//
// The addresses are those that were in the folder before the agent started, and a repository that it makes itself can't be pushed. For the next agent
// that one was there before, so somebody has to agree to each address that wasn't there from the beginning, see agreed.go.
//
// Without the sandbox, an agent of the person works in all of their repositories, see Everywhere. What is given up then is where an address comes from: it can
// be from the agent. Nothing would be won by refusing that, because commands without a sandbox can open the login by themselves. All else stays: git doesn't run
// in the repository, so its hooks, programs and links count for nothing, the address has to lead to another computer, and each push has its permission. The question
// about it names the address, and an answer only counts for that one.
package remote

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"mvdan.cc/sh/v3/syntax"

	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/repositories"
)

// Remotes are those of the repositories in the folder of one agent.
type Remotes struct {
	own          string // a folder that the agent can't open
	found        repositories.Found
	repositories []*repository
	inFolder     int // how many of them Look was given. They are the first
	everywhere   bool
	closed       string     // the folder that Everywhere leaves out
	agree        Agree      // nil when nobody has to be asked about an address
	numbers      sync.Mutex // for the repositories, which Everywhere adds to
	mu           sync.Mutex // one at a time: they share the folder
}

type repository struct {
	number int
	path   string // the folder that belongs to it, or the first worktree when it is elsewhere
	// broken is why it can't be used. Only who wants to use this one is told.
	broken error
	// odd says that it names a program for fetching, which isn't run here.
	odd bool
	// elsewhere says that it has another server for files of Git LFS.
	elsewhere bool
	// partial says that it was cloned without some files (git clone --filter), which its remote has. Known once there is a copy.
	partial bool
	remotes map[string]addresses
	// Where it is, which one that is, and how it names objects.
	git    string
	is     os.FileInfo
	format string
}

type addresses struct{ push, fetch string }

// Action is something that was checked, and not done yet.
type Action struct {
	// Permission is the one that counts for it, or empty when it does nothing that anybody has to allow. Exact is what will run.
	Permission protocol.Asked
	Exact      string
	Folder     string // of the repository
	// Commit is the one that it is about. Exact has only the start of it, and an agent can make two that start alike.
	Commit string
	// Asked is that somebody said yes to exactly this already, because it is for an address that wasn't used before.
	Asked bool
	Do    func(context.Context) (Done, error)
}

// Done is what the agent hears.
type Done struct {
	Text string
	// Folder is where it was done.
	Folder string
	// Then is a command that the agent has to run in its folder, because nobody else runs git there. It is for bash.
	Then string
	// PowerShell is the same command for PowerShell, where Then isn't one of that too.
	PowerShell string
	// Files are for that command, and have to be put where it finds them. The command has "{}/" and the name for each of them.
	Files map[string]string
}

const (
	atOnce = 8 // repositories that are looked at
	// longest is how long that can take for one. An agent can have made it, with settings that lead to something that never ends.
	longest       = 10 * time.Second
	largestConfig = 1 << 20
)

// Look finds the remotes of the repositories, before the agent starts. `own` is an empty folder. What is wrong with one of them doesn't stop the others.
func Look(ctx context.Context, own string, found repositories.Found) (*Remotes, error) {
	r := &Remotes{own: own, found: found}
	known := map[string]*repository{}
	for _, p := range found.Places {
		if p.Broken != nil || p.Common == "" {
			continue // found.Of says so
		}
		one := known[p.Common]
		if one == nil { // its worktrees have the same remotes
			one = &repository{number: len(r.repositories), path: p.Path, git: p.Common, remotes: map[string]addresses{}}
			known[p.Common] = one
			r.repositories = append(r.repositories, one)
		}
		if !p.Worktree {
			one.path = p.Path
		}
	}
	var looking sync.WaitGroup
	places := make(chan struct{}, atOnce)
	for _, one := range r.repositories {
		places <- struct{}{}
		looking.Go(func() {
			defer func() { <-places }()
			one.broken = r.look(ctx, one)
		})
	}
	looking.Wait()
	r.inFolder = len(r.repositories)
	return r, ctx.Err()
}

// Everywhere is for an agent of the person without the sandbox. It adds all repositories of the person on this computer, wherever they are, and those that are
// made while the agent runs, but none in the folder `closed`. They aren't searched for: each is looked at when the agent names it.
//
// What was there before the agent started doesn't count then, also not in its folder. Outpost can't know that about a repository that it sees for the first
// time, and an agent that can change all files can make an old one look like it. So the address is the one of this moment. The person is asked about exactly
// that one, and when it is another one by the time of the push, nothing is pushed.
func (r *Remotes) Everywhere(closed string) {
	if real, err := filepath.EvalSymlinks(closed); err == nil {
		closed = real
	}
	r.everywhere, r.closed = true, closed
}

// look reads the settings of one repository.
func (r *Remotes) look(ctx context.Context, one *repository) error {
	ctx, done := context.WithTimeout(ctx, longest)
	defer done()
	err := r.read(ctx, one)
	if ctx.Err() != nil {
		return fmt.Errorf("looking at the settings of %s took too long", one.git)
	}
	return err
}

func (r *Remotes) read(ctx context.Context, one *repository) (err error) {
	if find("git") == "" {
		return errors.New("git isn't installed on this computer")
	}
	if one.is, err = os.Lstat(one.git); err != nil {
		return err
	}
	if !one.is.IsDir() {
		return fmt.Errorf("%s isn't a folder", one.git)
	}
	config := filepath.Join(one.git, "config")
	if info, err := os.Stat(config); err != nil || !info.Mode().IsRegular() || info.Size() > largestConfig {
		return fmt.Errorf("%s has no settings that git wrote", one.git)
	}
	// An agent can have made this repository before, and a link can lead to a file of the person that it can't open
	if to, err := filepath.EvalSymlinks(config); err != nil || !within(to, one.git) && !within(to, r.found.Folder) {
		return fmt.Errorf("the settings of %s are elsewhere", one.git)
	}
	// Only this one file, and no others that it names: an agent can have them lead to something that never ends
	out, err := r.git(ctx, "", "config", "--file", config, "--no-includes", "--null", "--list")
	if err != nil {
		return fmt.Errorf("git can't read the settings of %s", one.git)
	}
	one.format = "sha1"
	for entry := range strings.SplitSeq(out, "\x00") {
		key, value, _ := strings.Cut(entry, "\n")
		if key == "extensions.objectformat" {
			one.format = formatOf(value)
		}
		one.odd = one.odd || oddForm.MatchString(key)
		one.elsewhere = one.elsewhere || lfsElsewhere.MatchString(key)
		rest, is := strings.CutPrefix(key, "remote.")
		name, pushes := strings.CutSuffix(rest, ".pushurl")
		if !pushes {
			var fetches bool
			name, fetches = strings.CutSuffix(rest, ".url")
			is = is && fetches
		}
		// The agent gets a command with this name in it
		if !is || value == "" || !branchForm.MatchString(name) || !branchFits(name) {
			continue
		}
		a := one.remotes[name]
		if pushes { // the first of several counts
			a.push = cmp.Or(a.push, value)
		} else {
			a.fetch = cmp.Or(a.fetch, value)
		}
		one.remotes[name] = a
	}
	return nil
}

func within(path, folder string) bool {
	rel, err := filepath.Rel(folder, path)
	return err == nil && filepath.IsLocal(rel)
}

// Broken says which repositories can't be used, and why.
func (r *Remotes) Broken() (why []error) {
	for _, p := range r.found.Places {
		if p.Broken != nil {
			why = append(why, fmt.Errorf("%s: %w", p.Path, p.Broken))
		}
	}
	for _, one := range r.repositories {
		if one.broken != nil {
			why = append(why, one.broken)
		}
	}
	return why
}

// WithLogin gives the names of remotes that have a login in their address. Every command of an agent can read and use it.
func (r *Remotes) WithLogin() (names []string) {
	for _, f := range r.repositories {
		for name, a := range f.remotes {
			for _, address := range []string{a.push, a.fetch} {
				if u, err := url.Parse(address); err == nil && u.User != nil && strings.HasPrefix(u.Scheme, "http") {
					if _, has := u.User.Password(); has || u.User.Username() != "git" {
						names = append(names, name+" in "+filepath.Base(f.path))
						break
					}
				}
			}
		}
	}
	slices.Sort(names)
	return names
}

var (
	nameForm   = regexp.MustCompile(`^[A-Za-z0-9_][\w.-]*$`)
	branchForm = regexp.MustCompile(`^[A-Za-z0-9_][\w./+#@=-]*$`)
	oddForm    = regexp.MustCompile(`^remote\..*\.(uploadpack|vcs)$`)
	hostForm   = regexp.MustCompile(`^([\w.-]+@)?([\w-][\w.-]+):[^:]`)
	logins     = regexp.MustCompile(`://[^/\s]+@`) // up to the last @, as git reads it
)

// branchFits says whether something can be the name of a branch, as git check-ref-format does. People read it in questions, so nothing is taken that they can't see
// or that turns the text around it. It has to be quoted in a command.
func branchFits(b string) bool {
	if b == "" || len(b) > 250 || b == "HEAD" || b == "@" || strings.ContainsAny(b[:1], "-+") || strings.HasPrefix(b, "refs/") || !utf8.ValidString(b) {
		return false
	}
	for _, c := range b {
		if !unicode.IsPrint(c) || strings.ContainsRune(" ~^:?*[\\", c) {
			return false
		}
	}
	for part := range strings.SplitSeq(b, "/") {
		if part == "" || part[0] == '.' || strings.HasSuffix(part, ".lock") {
			return false
		}
	}
	return !strings.Contains(b, "..") && !strings.Contains(b, "@{") && !strings.HasSuffix(b, ".")
}

// away says that an address leads to another computer. A path on this one is refused: a push there runs the hooks of that repository, and an agent
// can have made it. One with a ? or # is refused too: what comes after that can look like the address of another server.
func away(address string) bool {
	if strings.HasPrefix(address, "-") {
		return false
	}
	if strings.Contains(address, "://") {
		if strings.ContainsAny(address, "?#") {
			return false
		}
		u, err := url.Parse(address)
		if err != nil || u.Hostname() == "" || strings.HasPrefix(u.Hostname(), "-") || !slices.Contains([]string{"https", "http", "ssh"}, u.Scheme) {
			return false
		}
		return u.Scheme != "ssh" || sameForSSH(address, u.Host)
	}
	return hostForm.MatchString(address) && !strings.ContainsAny(address, "[]") // such as git@github.com:sam/shop.git. "C:\shop" has only one letter
}

// sameForSSH says that git finds this server in an address with ssh too. It decodes all of it first, and a server in [ ] counts wherever it is.
func sameForSSH(address, host string) bool {
	_, rest, _ := strings.Cut(address, "://")
	rest, err := url.PathUnescape(rest)
	front, _, _ := strings.Cut(rest, "/")
	return err == nil && front[strings.LastIndex(front, "@")+1:] == host && strings.Count(rest, "[") == strings.Count(host, "[")
}

// shown is an address without the login in it, or a text with addresses.
func shown(address string) string { return logins.ReplaceAllString(address, "://") }

// repository gives the one that a folder is in. Without a folder, it is the only one that there is. Whatever an agent does to the folders meanwhile, this
// can only give one that was there before it started, but with Everywhere.
func (r *Remotes) repository(ctx context.Context, path string) (*repository, error) {
	if path == "" {
		if r.inFolder == 1 {
			if r.everywhere {
				return r.now(ctx, r.repositories[0].path)
			}
			return r.repositories[0], r.repositories[0].broken
		}
		path = r.found.Folder
		if !slices.ContainsFunc(r.found.Places, func(p repositories.Place) bool { return p.Path == path }) {
			return nil, errors.New("say which repository this is about, with the full path of a folder in it")
		}
	}
	if !filepath.IsAbs(path) {
		return nil, errors.New("give the folder as a full path")
	}
	path, err := filepath.EvalSymlinks(path)
	if err != nil {
		return nil, errors.New("this folder isn't there")
	}
	if r.everywhere {
		return r.now(ctx, path)
	}
	if !within(path, r.found.Folder) {
		return nil, fmt.Errorf("this is outside of your folder, %s", r.found.Folder)
	}
	if place, err := r.found.Of(path); err == nil && place.Broken == nil {
		// Which one it is counts, and not what it is called
		is, err := os.Stat(place.Common)
		if err != nil {
			return nil, err
		}
		for _, one := range r.repositories {
			if one.is != nil && os.SameFile(is, one.is) || one.is == nil && one.git == place.Common {
				return one, one.broken
			}
		}
	}
	for at := path; within(at, r.found.Folder); at = filepath.Dir(at) {
		if _, err := os.Lstat(filepath.Join(at, ".git")); err != nil {
			continue
		}
		for _, p := range r.found.Places {
			if p.Path == at && p.Broken != nil {
				return nil, fmt.Errorf("the repository in %s can't be used: %w", at, p.Broken)
			}
		}
		return nil, fmt.Errorf("the repository in %s wasn't there when you started, such as one that you cloned. Outpost doesn't use the Git login of this computer for it, "+
			"because its addresses can come from you. Say so in the chat: it can be pushed from outside Outpost, or allowed in a new chat", at)
	}
	return nil, fmt.Errorf("%s isn't in a repository", path)
}

// now gives a repository as it is at this moment, for Everywhere. Nothing of an earlier look counts: an agent can move a repository, delete it, and clone another
// one to the same place, which can even get the same number from the file system. So what is pushed always goes to the address that belongs to it now.
//
// It has to be the person's own. git doesn't work in one of another user of the computer either, because its settings are from them.
func (r *Remotes) now(ctx context.Context, path string) (*repository, error) {
	at := path
	for {
		if _, err := os.Lstat(filepath.Join(at, ".git")); err == nil {
			break
		}
		if filepath.Dir(at) == at {
			return nil, fmt.Errorf("%s isn't in a repository", path)
		}
		at = filepath.Dir(at)
	}
	place, err := repositories.At(at)
	if err != nil {
		return nil, fmt.Errorf("the repository in %s can't be used: %w", at, err)
	}
	if repositories.In(place.Path, r.closed) || repositories.In(place.Common, r.closed) {
		return nil, errors.New("the settings of Outpost are closed for agents")
	}
	if !mine(place.Common) || !mine(filepath.Join(place.Common, "config")) {
		return nil, fmt.Errorf("the repository in %s belongs to another user of this computer, so Outpost doesn't use the login of the person for it", at)
	}
	one := &repository{path: place.Path, git: place.Common, remotes: map[string]addresses{}}
	if place.Worktree {
		if main, err := repositories.At(filepath.Dir(place.Common)); err == nil && main.Common == place.Common {
			one.path = main.Path
		}
	}
	if err := r.look(ctx, one); err != nil {
		return nil, err
	}
	// Only the number is taken over, for the copy that was made of it, so that the next push is quick. The copy is brought up to date each time
	r.numbers.Lock()
	defer r.numbers.Unlock()
	for _, known := range r.repositories {
		if known.git == one.git && known.is != nil && os.SameFile(known.is, one.is) && known.format == one.format {
			one.number = known.number
			return one, nil
		}
	}
	one.number = len(r.repositories)
	r.repositories = append(r.repositories, one)
	return one, nil
}

// mine is for tests, which can't make something that belongs to someone else.
var mine = repositories.Mine

func (r *Remotes) find(ctx context.Context, path, name string) (*repository, addresses, error) {
	f, err := r.repository(ctx, path)
	if err != nil {
		return nil, addresses{}, err
	}
	if f.odd {
		return f, addresses{}, fmt.Errorf("the settings of git in %s have a program for a remote (uploadpack or vcs). Outpost doesn't push from such a folder", f.path)
	}
	a, ok := f.remotes[name]
	if !ok && r.everywhere {
		return f, a, fmt.Errorf("%s has no remote with this name", f.path)
	}
	if !ok {
		return f, a, fmt.Errorf("%s had no remote with this name when you started. One that was added later doesn't count", f.path)
	}
	a.push = cmp.Or(a.push, a.fetch)
	a.fetch = cmp.Or(a.fetch, a.push)
	if !away(a.push) || !away(a.fetch) {
		return f, a, errors.New("Outpost only works with remotes that have an https, http or ssh address, without a ? or # in it")
	}
	return f, a, nil
}

// Push checks a push of one branch. main, master and the default branch of the remote have a permission of their own.
func (r *Remotes) Push(ctx context.Context, path, name, branch string, replace bool) (*Action, error) {
	f, a, err := r.find(ctx, path, name)
	if err != nil {
		return nil, err
	}
	if !branchFits(branch) {
		return nil, fmt.Errorf("%q isn't a name that a branch can have here. Give the name of one, such as fix-login. Tags and deleting branches are up to the person", branch)
	}
	// Taken before anybody is asked: a yes counts for this commit, and not for what comes onto the branch meanwhile
	commit, err := r.at(ctx, f, "refs/heads/"+branch)
	if err != nil {
		return nil, fmt.Errorf("the branch %s couldn't be read. Is it there? %w", branch, err)
	}
	ctx = r.inside(ctx, f, a.push)
	args := []string{"push"}
	if replace {
		args = append(args, "--force-with-lease")
	}
	needs := &use{permission: protocol.AskedPullRequest, folder: f.path, exact: func(address string) string {
		return quoted(append([]string{"git"}, append(args, address, fmt.Sprintf("%.12s:%s", commit, branch))...))
	}}
	if isMain(branch) {
		needs.permission = protocol.AskedPushMain
	}
	there, main := map[string]string(nil), ""
	to, err := r.reach(ctx, a.push, needs, func(at string) (err error) {
		there, main, err = r.there(ctx, at)
		return err
	})
	if err != nil {
		return nil, err
	}
	action := &Action{Permission: protocol.AskedPullRequest, Folder: f.path, Commit: commit}
	if isMain(branch) || branch == main {
		action.Permission = protocol.AskedPushMain
		if replace {
			return nil, fmt.Errorf("%s is never replaced, only added to", branch)
		}
	}
	if main == "" { // the remote has none, or it isn't there yet: then this can be the one
		action.Permission = protocol.AskedPushMain
	}
	action.Exact = needs.exact(shown(to))
	action.Asked = needs.saidTo(action)
	// Hooks of the folder can't run: this is another repository. Settings of the person that would push more than this branch are off
	push := []string{"-c", "push.followTags=false", "push", "--quiet", "--no-verify", "--recurse-submodules=no"}
	if had := there[branch]; replace && had != "" {
		// What the agent saw last is what may be replaced, so that it doesn't throw away what others pushed since
		if seen, err := r.at(ctx, f, "refs/remotes/"+name+"/"+branch); err != nil || seen != had {
			return nil, errors.New("there are commits on the remote that you haven't fetched. Fetch, look at them, and then try again")
		}
		push = append(push, "--force-with-lease=refs/heads/"+branch+":"+had)
	}
	files, err := r.large(ctx, f, name, commit, there)
	if err != nil {
		return nil, err
	}
	action.Do = func(now context.Context) (Done, error) {
		ctx := same(now, ctx)
		r.mu.Lock()
		defer r.mu.Unlock()
		if err := r.sendLarge(ctx, f, to, files); err != nil {
			return Done{}, err
		}
		said, err := r.out(lacks(ctx, f, to), r.path(f), "https:http:ssh", append(push, "--", to, commit+":refs/heads/"+branch)...)
		if err != nil {
			return Done{}, whole(f, err)
		}
		with := ""
		if len(files) > 0 {
			with = fmt.Sprintf(" with %d files of Git LFS", len(files))
		}
		ref := "refs/remotes/" + name + "/" + branch
		return Done{
			Text:       strings.TrimSpace(fmt.Sprintf("Pushed %s to %s (%s), at %.12s%s.\n%s", branch, name, shown(to), commit, with, said)),
			Folder:     cmp.Or(path, f.path),
			Then:       quoted([]string{"git", "update-ref", ref, commit}),
			PowerShell: "git update-ref " + PowerShell(ref) + " " + commit,
		}, nil
	}
	return action, nil
}

// at takes a branch from the folder, and says which commit it has.
func (r *Remotes) at(ctx context.Context, f *repository, ref string) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	repository, err := r.ownFor(ctx, f)
	if err != nil {
		return "", err
	}
	if _, err := r.take(ctx, repository, f, "+"+ref+":refs/agent/at"); err != nil {
		return "", err
	}
	commit, err := r.git(ctx, repository, "rev-parse", "--verify", "refs/agent/at")
	return strings.TrimSpace(commit), err
}

func isMain(branch string) bool {
	return slices.Contains([]string{"main", "master"}, strings.ToLower(branch))
}

// there gives the branches of a remote with their commits, and which one is the default.
func (r *Remotes) there(ctx context.Context, address string) (branches map[string]string, main string, err error) {
	out, err := r.out(ctx, "", "https:http:ssh", "ls-remote", "--symref", "--", address, "HEAD", "refs/heads/*")
	if err != nil {
		return nil, "", err
	}
	branches = map[string]string{}
	for line := range strings.Lines(out) {
		what, ref, _ := strings.Cut(strings.TrimSpace(line), "\t")
		if to, symbolic := strings.CutPrefix(what, "ref: refs/heads/"); symbolic && ref == "HEAD" {
			main = to
		} else if b, ok := strings.CutPrefix(ref, "refs/heads/"); ok {
			branches[b] = what
		}
	}
	return branches, main, nil
}

// reach does something at the address of a remote, or where its server sends git on to, such as from http to https. It says which address that was.
//
// git would follow that by itself. But a server can answer each time as it likes, and then a push would go elsewhere than what was looked at and what the person
// was asked about. So nothing here follows, and the address that this gives has to be used for all that comes after it.
// Nothing is sent to an address that nobody agreed to.
func (r *Remotes) reach(ctx context.Context, address string, u *use, do func(string) error) (string, error) {
	if err := r.allow(ctx, address, u); err != nil {
		return "", err
	}
	err := do(address)
	if err == nil || !strings.Contains(err.Error(), "The requested URL returned error: 30") {
		return address, err
	}
	// What is wrong there isn't told: it can be from a server that only this computer reaches
	_, said, err := r.both(ctx, "", "https:http", "-c", "http.followRedirects=initial", "ls-remote", "--", address, "HEAD")
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	at := ""
	for line := range strings.Lines(said) { // the last one is where it ends
		if to, is := strings.CutPrefix(strings.TrimSpace(line), "warning: redirecting to "); is {
			at = strings.TrimRight(to, "/")
		}
	}
	if err != nil || !away(at) {
		return "", fmt.Errorf("the server of %s sends git on to another address, and Outpost can't use that one", shown(address))
	}
	at = withLogin(at, address)
	if !fits(at, address) {
		if err := r.allow(ctx, at, u); err != nil {
			return "", err
		}
	}
	return at, do(at)
}

// withLogin gives an address the login of another one on the same server. git leaves it out when it says where it was sent on to.
func withLogin(address, from string) string {
	to, err := url.Parse(address)
	u, other := url.Parse(from)
	if err != nil || other != nil || to.User != nil || !strings.EqualFold(to.Hostname(), u.Hostname()) || to.Scheme != "https" && to.Scheme != u.Scheme {
		return address
	}
	to.User = u.User
	return to.String()
}

// MayFetch asks about the address that Fetch would use, when that is needed.
func (r *Remotes) MayFetch(ctx context.Context, path, name string) error {
	f, a, err := r.find(ctx, path, name)
	if err != nil {
		return err
	}
	return r.allow(ctx, a.fetch, fetching(f))
}

func fetching(f *repository) *use {
	return &use{permission: protocol.AskedPullRequest, folder: f.path, exact: func(address string) string { return quoted([]string{"git", "fetch", address}) }}
}

// Fetch gets all branches and tags of a remote. It gives them to the agent in a file, because git can't run in its folder here.
func (r *Remotes) Fetch(ctx context.Context, path, name string) (Done, error) {
	f, a, err := r.find(ctx, path, name)
	if err != nil {
		return Done{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	repository, err := r.ownFor(ctx, f)
	if err != nil {
		return Done{}, err
	}
	// First what is in the folder, so that only the rest has to be given
	if _, err := r.take(ctx, repository, f, "--prune", "+refs/*:refs/folder/*"); err != nil {
		return Done{}, err
	}
	ctx = r.inside(ctx, f, a.fetch)
	to, err := r.reach(ctx, a.fetch, fetching(f), func(at string) error {
		lctx, from := lacks(ctx, f, at), at
		args := []string{"fetch", "--quiet", "--prune", "--no-tags", "--no-recurse-submodules", "--no-write-fetch-head"}
		if f.partial {
			from = lacking
			// Fetch commits and trees first, then missing blobs without a filter. Git 2.43's promisor fetch passes
			// --filter=blob:none, and upload-pack drops a wanted blob when a tree containing it is wanted in the same batch.
			args = append(args, "--filter=blob:none")
		}
		if _, err := r.out(lctx, repository, "https:http:ssh", append(args, "--", from,
			"+refs/heads/*:refs/remote/heads/*", "+refs/tags/*:refs/remote/tags/*")...); err != nil {
			return err
		}
		if !f.partial {
			return nil
		}
		out, err := r.git(ctx, repository, "rev-list", "--objects", "--missing=print", "--glob=refs/remote/*", "--not", "--glob=refs/folder/*")
		if err != nil {
			return err
		}
		var missing []string
		for line := range strings.Lines(out) {
			if rest, ok := strings.CutPrefix(strings.TrimSpace(line), "?"); ok {
				if oid, _, _ := strings.Cut(rest, " "); oid != "" {
					missing = append(missing, oid)
				}
			}
		}
		if len(missing) == 0 {
			return nil
		}
		_, err = r.out(reads(lctx, strings.Join(missing, "\n")+"\n"), repository, "https:http:ssh",
			"-c", "fetch.negotiationAlgorithm=noop", "fetch", "--quiet", "--no-tags", "--no-recurse-submodules", "--no-write-fetch-head", "--no-filter", "--stdin", "--", from)
		return err
	})
	if err != nil {
		return Done{}, whole(f, err)
	}
	list, err := r.git(ctx, repository, "for-each-ref", "--format=%(objectname) %(refname)", "refs/remote", "refs/folder")
	if err != nil {
		return Done{}, err
	}
	has := map[string]string{}
	for line := range strings.Lines(list) {
		commit, ref, _ := strings.Cut(strings.TrimSpace(line), " ")
		has[ref] = commit
	}
	updates, count, left := []string{}, 0, []string{}
	branches := map[string]bool{}
	for ref, commit := range has {
		if b, ok := strings.CutPrefix(ref, "refs/remote/heads/"); ok {
			count++
			if branches[b] = true; !branchFits(b) {
				left = append(left, strconv.Quote(b))
			} else if has["refs/folder/remotes/"+name+"/"+b] != commit {
				updates = append(updates, fmt.Sprintf("update refs/remotes/%s/%s %s\n", name, b, commit))
			}
		} else if t, ok := strings.CutPrefix(ref, "refs/remote/tags/"); ok && has["refs/folder/tags/"+t] == "" {
			if !branchFits(t) {
				left = append(left, strconv.Quote(t))
			} else {
				updates = append(updates, fmt.Sprintf("create refs/tags/%s %s\n", t, commit))
			}
		}
	}
	gone, deletes := r.gone(ctx, name, has, branches)
	more := ""
	if len(gone) > 0 {
		more += fmt.Sprintf(" Gone there, and still in your folder: %s. To remove one, run git branch -dr %s/<name>.", some(gone), name)
	}
	if len(left) > 0 {
		more += fmt.Sprintf(" Left out, because of their names: %s.", some(left))
	}
	if len(updates)+len(deletes) == 0 {
		return Done{Folder: cmp.Or(path, f.path), Text: fmt.Sprintf("Nothing is new on %s, which has %d branches.", name, count) + more}, nil
	}
	done := Done{
		Folder: cmp.Or(path, f.path),
		Text:   fmt.Sprintf("Fetched %s: %d branches and tags are new or different, and %d are gone.", name, len(updates), len(deletes)) + more,
		Files:  map[string]string{},
	}
	if len(deletes) == 0 {
		done.Text = fmt.Sprintf("Fetched %s: %d branches and tags are new or different.", name, len(updates)) + more
	}
	// What is gone goes first, and by itself: git can't put fix/login in the place of fix in one step.
	// The agent runs this without a question and can change the files before, so the command says itself what it takes from them: nothing but branches of this
	// remote, and tags that aren't there
	branch := "refs/remotes/" + name + "/"
	for _, file := range []struct {
		name  string
		lines []string
		takes [][2]string // how lines start, and what they are for PowerShell
	}{
		{"gone", deletes, [][2]string{{"delete " + branch, "git update-ref -d $one[1]"}}},
		{"refs", updates, [][2]string{{"update " + branch, "git update-ref $one[1] $one[2]"}, {"create refs/tags/", "git update-ref $one[1] $one[2] ('0' * $one[2].Length)"}}},
	} {
		if len(file.lines) == 0 {
			continue
		}
		slices.Sort(file.lines)
		at := r.path(f) + "." + file.name
		if err := os.WriteFile(at, []byte(strings.Join(file.lines, "")), 0o600); err != nil {
			return Done{}, err
		}
		done.Files[file.name] = at
		if done.Then != "" {
			done.Then, done.PowerShell = done.Then+" && ", done.PowerShell+"; "
		}
		done.Then += "grep"
		// PowerShell can't give lines to a program as they are: it puts line ends of Windows on them, which git takes for a part of the name
		done.PowerShell += "Get-Content -Encoding UTF8 -LiteralPath {}/" + file.name + " | ForEach-Object { $one = $_ -split ' '; "
		for _, takes := range file.takes {
			done.Then += " -e '^" + strings.ReplaceAll(takes[0], ".", "[.]") + "'"
			done.PowerShell += "if ($_.StartsWith('" + takes[0] + "', 'Ordinal')) { " + takes[1] + " } "
		}
		done.Then += " {}/" + file.name + " | git update-ref --stdin"
		done.PowerShell += "}"
	}
	bundle := r.path(f) + ".bundle"
	os.Remove(bundle)
	// With --objects, because a tag with a message is an object of its own, which can be on a commit that is there already
	news, err := r.git(ctx, repository, "rev-list", "--objects", "--missing=allow-any", "--max-count=1", "--glob=refs/remote/*", "--not", "--glob=refs/folder/*")
	if err != nil {
		return Done{}, whole(f, err)
	}
	if strings.TrimSpace(news) != "" {
		create := []string{"bundle", "create", "--quiet", bundle, "--glob=refs/remote/*", "--not", "--glob=refs/folder/*"}
		if f.partial { // it can't have what is only written as a difference to an older file
			create = append([]string{"-c", "pack.window=0", "-c", "pack.depth=0"}, create...)
		}
		if _, err := r.git(lacks(ctx, f, to), repository, create...); err != nil {
			return Done{}, whole(f, err)
		}
		done.Files["bundle"] = bundle
		done.Then = "git bundle unbundle {}/bundle > /dev/null && " + done.Then
		done.PowerShell = "git bundle unbundle {}/bundle | Out-Null; if ($LASTEXITCODE -eq 0) { " + done.PowerShell + " }"
	}
	return done, nil
}

// gone are the branches that the folder has of a remote, and that aren't there any more. `deletes` are lines for those that have to go: what has a name that is in
// the way of another one, or all of them when the person set that for git (fetch.prune).
func (r *Remotes) gone(ctx context.Context, name string, has map[string]string, branches map[string]bool) (gone, deletes []string) {
	set, _ := r.git(ctx, "", "config", "--type=bool", "--get", "fetch.prune")
	for ref := range has {
		b, ok := strings.CutPrefix(ref, "refs/folder/remotes/"+name+"/")
		if !ok || b == "HEAD" || branches[b] || !branchFits(b) {
			continue
		}
		goes := strings.TrimSpace(set) == "true"
		for other := range branches {
			goes = goes || strings.HasPrefix(other, b+"/") || strings.HasPrefix(b, other+"/")
		}
		if goes {
			deletes = append(deletes, "delete refs/remotes/"+name+"/"+b+"\n")
		} else {
			gone = append(gone, b)
		}
	}
	return gone, deletes
}

// some gives the first of many names.
func some(names []string) string {
	slices.Sort(names)
	if len(names) > 10 {
		return fmt.Sprintf("%s and %d more", strings.Join(names[:10], ", "), len(names)-10)
	}
	return strings.Join(names, ", ")
}

// PullRequest checks one on GitHub, for a branch that was pushed.
func (r *Remotes) PullRequest(ctx context.Context, path, name, branch, base, title, body string, draft bool) (*Action, error) {
	f, a, err := r.find(ctx, path, name)
	if err != nil {
		return nil, err
	}
	// In a fork, it is owner:branch
	from, of, fork := strings.Cut(branch, ":")
	if fork && (!nameForm.MatchString(from) || !branchFits(of)) || !fork && !branchFits(branch) || base != "" && !branchFits(base) {
		return nil, errors.New("give the name of the branch, or owner:branch when it is in a fork, and of the one that it should go into")
	}
	if strings.TrimSpace(title) == "" {
		return nil, errors.New("it needs a title")
	}
	repository, err := r.onHub(r.inside(ctx, f, a.push), a.push)
	if err != nil {
		return nil, err
	}
	args := []string{"pr", "create", "--repo", repository, "--head", branch, "--title=" + title, "--body=" + body}
	if base != "" {
		args = append(args, "--base", base)
	}
	if draft {
		args = append(args, "--draft")
	}
	if find("gh") == "" { // a link does nothing, so nobody has to allow it
		link := url.URL{Scheme: "https"}
		link.Host, link.Path, _ = strings.Cut(repository, "/")
		link.Path = "/" + link.Path + "/compare/"
		if base != "" {
			link.Path += base + "..."
		}
		link.Path += branch
		link.RawQuery = url.Values{"expand": {"1"}, "title": {title}}.Encode()
		text := "There is no pull request yet: GitHub's program \"gh\" isn't installed on this computer. Give the person this link, where they can create it: " + link.String()
		return &Action{Folder: f.path, Do: func(context.Context) (Done, error) { return Done{Text: text}, nil }}, nil
	}
	action := &Action{Permission: protocol.AskedPullRequest, Folder: f.path, Exact: quoted(append([]string{"gh"}, args...)), Do: func(ctx context.Context) (Done, error) {
		said, err := r.hub(ctx, args...)
		return Done{Text: "Created: " + said}, err
	}}
	needs := &use{permission: action.Permission, folder: f.path, exact: func(string) string { return action.Exact }}
	if err := r.allow(ctx, a.push, needs); err != nil {
		return nil, err
	}
	action.Asked = needs.saidTo(action)
	return action, nil
}

// Merge checks merging a pull request. It is as much as a push to main.
func (r *Remotes) Merge(ctx context.Context, path, name string, number int, how string) (*Action, error) {
	f, a, err := r.find(ctx, path, name)
	if err != nil {
		return nil, err
	}
	how = cmp.Or(how, "merge")
	if number < 1 || !slices.Contains([]string{"merge", "squash", "rebase"}, how) {
		return nil, errors.New("give the number of a pull request, and merge, squash or rebase")
	}
	repository, err := r.onHub(r.inside(ctx, f, a.push), a.push)
	if err != nil {
		return nil, err
	}
	if find("gh") == "" {
		return nil, errors.New("GitHub's program \"gh\" isn't installed on this computer, so it has to be merged elsewhere")
	}
	if err := r.allow(ctx, a.push, &use{permission: protocol.AskedPullRequest, folder: f.path, exact: func(string) string {
		return quoted([]string{"gh", "pr", "view", fmt.Sprint(number), "--repo", repository})
	}}); err != nil {
		return nil, err
	}
	is, err := r.pull(ctx, repository, number)
	if err != nil {
		return nil, err
	}
	if is.State != "OPEN" {
		return nil, fmt.Errorf("pull request %d isn't open. Its state is %s", number, strings.ToLower(is.State))
	}
	// What is merged is what it has now, and not what somebody pushes to its branch after the yes
	args := []string{"pr", "merge", fmt.Sprint(number), "--repo", repository, "--" + how, "--match-head-commit", is.Commit}
	return &Action{Permission: protocol.AskedPushMain, Folder: f.path, Exact: quoted(append([]string{"gh"}, args...)), Do: func(ctx context.Context) (Done, error) {
		said, err := r.hub(ctx, args...)
		if err != nil {
			return Done{}, err
		}
		return Done{Text: strings.TrimSpace(r.merged(ctx, repository, number) + " " + said)}, nil
	}}, nil
}

// merged says what became of a pull request that gh merged without an error. That can also be that it waits for its turn, and gh doesn't say that here.
func (r *Remotes) merged(ctx context.Context, repository string, number int) string {
	is, err := r.pull(ctx, repository, number)
	if err == nil && is.State == "OPEN" { // GitHub can need a moment
		select {
		case <-ctx.Done():
		case <-time.After(time.Second):
			is, err = r.pull(ctx, repository, number)
		}
	}
	switch {
	case err != nil:
		return "GitHub took it, but whether it is merged couldn't be read. Look at the pull request before you go on: " + err.Error()
	case is.State != "MERGED":
		return "It is not merged yet. GitHub has it in the merge queue, or waits for its checks."
	case is.Merge.Commit != "":
		return fmt.Sprintf("Merged, as %.12s.", is.Merge.Commit)
	}
	return "Merged."
}

// pull is what GitHub says about a pull request.
type pull struct {
	State  string `json:"state"`
	Commit string `json:"headRefOid"`
	Merge  struct {
		Commit string `json:"oid"`
	} `json:"mergeCommit"`
}

func (r *Remotes) pull(ctx context.Context, repository string, number int) (is pull, err error) {
	said, err := r.hub(ctx, "pr", "view", fmt.Sprint(number), "--repo", repository, "--json", "state,headRefOid,mergeCommit")
	if err != nil {
		return is, err
	}
	if err := json.Unmarshal([]byte(said), &is); err != nil || !validOID(is.Commit) {
		return is, errors.New("gh didn't say which commit this pull request has")
	}
	return is, nil
}

// onHub is a repository as gh wants it: host/owner/name. What the person has set for git and ssh can have another name for the server, or for all of it.
//
// gh sends the token for GitHub Enterprise to any host that it is given, and an agent can have chosen this one. So only those count that the person uses it for.
func (r *Remotes) onHub(ctx context.Context, address string) (string, error) {
	other := errors.New("this only works for a repository on GitHub, or on a server of GitHub Enterprise that its program \"gh\" is logged in to. " +
		"For others, give the person the link that the push gave")
	if to, err := r.out(ctx, "", "https:http:ssh", "ls-remote", "--get-url", "--", address); err == nil { // connects to nothing
		address = strings.TrimSpace(to)
	}
	host, path, overSSH := "", "", true
	if u, err := url.Parse(address); err == nil && strings.Contains(address, "://") {
		host, path, overSSH = u.Hostname(), u.Path, u.Scheme == "ssh"
	} else if before, after, ok := strings.Cut(address, ":"); ok {
		host, path = before[strings.LastIndex(before, "@")+1:], after
	}
	path = strings.TrimSuffix(strings.Trim(path, "/"), ".git")
	owner, name, ok := strings.Cut(path, "/")
	if !ok || !nameForm.MatchString(owner) || !regexp.MustCompile(`^[\w.-]+$`).MatchString(name) || !nameForm.MatchString(host) {
		return "", other
	}
	if ssh := find("ssh"); overSSH && ssh != "" {
		ctx, done := context.WithTimeout(ctx, longest)
		defer done()
		said, _, _ := r.run(ctx, ssh, []string{"-G", "--", host}) // only says what is set for it
		for line := range strings.Lines(said) {
			if to, is := strings.CutPrefix(strings.TrimSpace(line), "hostname "); is && nameForm.MatchString(to) {
				host = to
			}
		}
	}
	host = strings.ToLower(host)
	if host == "ssh.github.com" || host == "www.github.com" {
		host = "github.com"
	}
	if host != "github.com" && !strings.HasSuffix(host, ".ghe.com") && !slices.Contains(hosts(), host) {
		return "", other
	}
	return host + "/" + owner + "/" + name, nil
}

// hosts are those that the person uses gh for. gh can't be asked: it says yes to all when there is a token for GitHub Enterprise.
func hosts() []string {
	all := []string{strings.ToLower(os.Getenv("GH_HOST"))}
	folder := os.Getenv("GH_CONFIG_DIR")
	if config := os.Getenv("XDG_CONFIG_HOME"); folder == "" && config != "" {
		folder = filepath.Join(config, "gh")
	}
	if data := os.Getenv("AppData"); folder == "" && runtime.GOOS == "windows" && data != "" {
		folder = filepath.Join(data, "GitHub CLI")
	}
	if home, err := os.UserHomeDir(); folder == "" && err == nil {
		folder = filepath.Join(home, ".config", "gh")
	}
	text, _ := os.ReadFile(filepath.Join(folder, "hosts.yml"))
	for line := range strings.Lines(string(text)) { // those at the top level
		if name, _, is := strings.Cut(strings.Trim(line, "\"'\r\n"), ":"); is && nameForm.MatchString(strings.Trim(name, "\"'")) {
			all = append(all, strings.ToLower(strings.Trim(name, "\"'")))
		}
	}
	return all
}

// ---- Running git

func (r *Remotes) path(f *repository) string {
	return filepath.Join(r.own, fmt.Sprintf("repository-%d", f.number))
}

// ownFor is the own repository for one of the folder. It stays until the agent ends, so that the next push is quick. What is in the copy counts as its own, so
// that the history isn't written once more.
//
// Files of the copy can be the same ones as in the folder, where an agent can change them, and git doesn't notice each time that they don't fit to their names.
// The server does. So a push is safe with them, and what is decided here by what a commit says needs apartFor.
func (r *Remotes) ownFor(ctx context.Context, f *repository) (string, error) {
	path := r.path(f)
	return path, r.make(ctx, f, path, "../../"+filepath.Base(r.copyOf(f))+"/objects\n")
}

// apartFor is another one, which has only what git looked at when it came in.
func (r *Remotes) apartFor(ctx context.Context, f *repository) (string, error) {
	path := r.path(f) + "-apart"
	return path, r.make(ctx, f, path, "")
}

func (r *Remotes) make(ctx context.Context, f *repository, path, alternates string) error {
	if _, err := os.Stat(path); err == nil {
		return nil
	}
	_, err := r.git(ctx, "", "init", "--quiet", "--bare", "--template=", "--object-format="+f.format, path)
	if err == nil && alternates != "" {
		err = os.WriteFile(filepath.Join(path, "objects", "info", "alternates"), []byte(alternates), 0o600)
	}
	if err != nil {
		os.RemoveAll(path)
	}
	return err
}

// take gets commits from the folder, through a copy of its repository.
func (r *Remotes) take(ctx context.Context, repository string, f *repository, refs ...string) (string, error) {
	args := []string{"fetch", "--quiet", "--no-tags", "--no-recurse-submodules", "--no-write-fetch-head", "--update-shallow"}
	if refs[0] == "--prune" {
		args, refs = append(args, "--prune"), refs[1:]
	}
	from, err := r.copied(ctx, f)
	if err != nil {
		return "", err
	}
	// Where the history of a shallow clone ends comes with the objects, and none are sent when they are there already
	ends, err := os.ReadFile(filepath.Join(from, "shallow"))
	if err == nil {
		err = os.WriteFile(filepath.Join(repository, "shallow"), ends, 0o600)
	} else if err = os.Remove(filepath.Join(repository, "shallow")); errors.Is(err, os.ErrNotExist) {
		err = nil
	}
	if err != nil {
		return "", err
	}
	said, err := r.out(ctx, repository, "file", append(append(args, "--", from), refs...)...)
	return said, whole(f, err)
}

// whole adds to an error what it can come from, when a repository has only a part of its commits.
func whole(f *repository, err error) error {
	if _, is := os.Lstat(filepath.Join(f.git, "objects", "info", "alternates")); err == nil || is != nil {
		return err
	}
	return fmt.Errorf("%w. This repository has only a part of its commits, and the rest is in another one, such as after git clone --shared. Outpost only takes what is "+
		"really in it. `git repack -a -d` and then deleting .git/objects/info/alternates gives it all of them", err)
}

func (r *Remotes) git(ctx context.Context, repository string, args ...string) (string, error) {
	return r.out(ctx, repository, "none", args...)
}

// out runs git in the own folder, or in the own repository. Only the named protocols can be used.
func (r *Remotes) out(ctx context.Context, repository, protocols string, args ...string) (string, error) {
	out, said, err := r.both(ctx, repository, protocols, args...)
	push := slices.Contains(args, "push")
	porcelain := push && slices.Contains(args, "--porcelain")
	if err != nil && !porcelain {
		return "", err
	}
	if push && !porcelain { // The remote can say something, such as where to make a pull request
		return said, nil
	}
	return out, err
}

// both is out with what git says besides, without logins in it.
func (r *Remotes) both(ctx context.Context, repository, protocols string, args ...string) (out, said string, err error) {
	program := find("git")
	if program == "" {
		return "", "", errors.New("git isn't installed on this computer")
	}
	safe := []string{"--no-pager", "-c", "core.hooksPath=" + filepath.Join(r.own, "no-hooks"), "-c", "core.fsmonitor=false", "-c", "maintenance.auto=false", "-c", "gc.auto=0",
		"-c", "http.followRedirects=false"} // see reach
	if repository != "" {
		safe = append(safe, "--git-dir="+repository)
	}
	// An agent can choose the server, so no program asks the person for a password, or gives theirs. Without GIT_ASKPASS, git goes by core.askPass and SSH_ASKPASS
	lazy := "1"
	if ctx.Value(lazily{}) != nil {
		protocols, lazy = "https:http:ssh", "0"
	}
	env := []string{"GIT_ALLOW_PROTOCOL=" + protocols, "GIT_NO_LAZY_FETCH=" + lazy, "GIT_TERMINAL_PROMPT=0", "GIT_ASKPASS=", "GCM_INTERACTIVE=never", "GIT_CEILING_DIRECTORIES=" + r.own}
	if strings.Contains(protocols, "http") {
		env = append(env, forRemotes(ctx)...)
	}
	return r.run(ctx, program, append(safe, args...), env...)
}

func (r *Remotes) hub(ctx context.Context, args ...string) (string, error) {
	out, _, err := r.run(ctx, find("gh"), args, "GH_PROMPT_DISABLED=1", "GH_NO_UPDATE_NOTIFIER=1", "NO_COLOR=1")
	if err != nil {
		return "", err
	}
	return out, nil
}

type input struct{} // in a context: what a program reads

func reads(ctx context.Context, text string) context.Context {
	return context.WithValue(ctx, input{}, text)
}

func (r *Remotes) run(ctx context.Context, program string, args []string, env ...string) (string, string, error) {
	cmd := exec.CommandContext(ctx, program, args...)
	cmd.Dir = r.own
	// Nobody could answer a question about a password
	cmd.Env = append(Environment(), append(env, "SSH_ASKPASS=", "SSH_ASKPASS_REQUIRE=never", "LC_ALL=C")...)
	apart(cmd)
	if in, ok := ctx.Value(input{}).(string); ok {
		cmd.Stdin = strings.NewReader(in)
	}
	cmd.WaitDelay = 2 * time.Second // ssh can go on to use its connection again (ControlPersist), and still has the pipe then
	var out, errs bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errs
	err := cmd.Run()
	said := shown(strings.TrimSpace(errs.String()))
	if err != nil && !errors.Is(err, exec.ErrWaitDelay) {
		if ctx.Err() != nil {
			return "", "", ctx.Err()
		}
		return out.String(), said, errors.New(cmp.Or(said, err.Error()))
	}
	return out.String(), said, nil
}

// Environment is that of the person, without what an agent or git around Outpost left in it.
func Environment() []string {
	environment := slices.DeleteFunc(os.Environ(), func(e string) bool {
		name, _, _ := strings.Cut(e, "=")
		if slices.Contains([]string{"GIT_SSH", "GIT_SSH_COMMAND"}, name) {
			return false
		}
		return slices.ContainsFunc([]string{"GIT_", "CLAUDE", "ANTHROPIC", "AI_AGENT", "MCP_", "OUTPOST_", "BASH_ENV"}, func(p string) bool {
			return strings.HasPrefix(name, p)
		})
	})
	if at := ofSession(); at != "" {
		environment = append(slices.DeleteFunc(environment, func(e string) bool { return strings.HasPrefix(e, "SSH_AUTH_SOCK=") }), "SSH_AUTH_SOCK="+at)
	}
	return environment
}

func find(program string) string {
	p, _ := exec.LookPath(program)
	return p
}

// PowerShell writes a text as PowerShell reads it. There, what ends a string in single quotes has to be there twice.
func PowerShell(text string) string { return "'" + quotes.Replace(text) + "'" }

var quotes = strings.NewReplacer("'", "''", "‘", "‘‘", "’", "’’", "‚", "‚‚", "‛", "‛‛")

// quoted writes a command as someone would type it.
func quoted(args []string) string {
	all := make([]string, len(args))
	for i, a := range args {
		q, err := syntax.Quote(a, syntax.LangBash)
		if err != nil {
			q = fmt.Sprintf("%q", a)
		}
		all[i] = q
	}
	return strings.Join(all, " ")
}

// Put copies the files of Done into a new folder below `into`, which an agent can write to. It can't be led elsewhere by a link there.
func (d Done) Put(into, name string) error {
	root, err := os.OpenRoot(into)
	if err != nil {
		return err
	}
	defer root.Close()
	if err := root.Mkdir(name, 0o700); err != nil {
		return err
	}
	for to, from := range d.Files {
		if err := put(root, filepath.Join(name, to), from); err != nil {
			return err
		}
	}
	return nil
}

func put(root *os.Root, to, from string) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := root.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	defer out.Close()
	_, err = io.Copy(out, in)
	return err
}
