package keep

import (
	"cmp"
	"context"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/filter"
	"github.com/oknormal/cloudready-outpost/internal/hold"
	"github.com/oknormal/cloudready-outpost/internal/paths"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/remote"
	"github.com/oknormal/cloudready-outpost/internal/repositories"
	"github.com/oknormal/cloudready-outpost/internal/sandbox"
)

// Around gives a job with its folders as they are now, and the repositories in them.
func (k *Keeper) Around(ctx context.Context, job agents.Job) (_ agents.Job, found repositories.Found, err error) {
	// Links are followed once, so that everything is about the same folder. The one that was chosen had none, so another agent made one that is there now.
	// On Windows the chosen one can have some, and is only looked at again
	chosen := job.Folder
	if job.Folder, err = Followed(chosen); err != nil {
		return job, found, err
	}
	if runtime.GOOS == "windows" {
		if _, err := k.Store.Usable(job.Folder); err != nil {
			return job, found, &agents.Failure{Reason: protocol.FolderGone, Err: err}
		}
	} else if job.Folder != chosen {
		return job, found, &agents.Failure{Reason: protocol.FolderGone, Err: fmt.Errorf("%s leads somewhere else now", chosen)}
	}
	if job.Project = Resolved(job.Project); !paths.Inside(job.Folder, job.Project) && !(job.Helps != "" && job.Anywhere()) || !IsFolder(job.Project) {
		job.Project = job.Folder
	}
	found, err = repositories.Find(ctx, job.Folder)
	if err != nil {
		return job, found, err
	}
	if job.Only && !job.Anywhere() {
		found = found.Only()
	}
	return job, found, nil
}

// ahead stands for the box of an agent that isn't there yet, as far as its instructions need one.
type ahead struct{ sandbox.Box }

func (ahead) Ports() []int           { return make([]int, ports) }
func (ahead) Limits() sandbox.Limits { return sandbox.LimitsHere() }
func (ahead) Held() []string         { return nil }

// IsFolder says whether there is a folder.
func IsFolder(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

// ports is how many ports of an agent the person can open.
const ports = 10

// Program is what an agent needs to run in the sandbox.
type Program struct {
	Path string   // the full path of what is started
	More []string // other programs and folders that it needs, for reading
	// Files are what it gets from the home folder and its commands don't, such as its login, as paths in there, and ReadOnly those that it can't change: what the
	// person's own agent runs or takes as instructions. What isn't there, or is a link, is left out. With "/*" it is all that is in a folder: the agent can make
	// something new beside that, which goes with the sandbox.
	Files, ReadOnly []string
	// Hidden are folders in Files that it can't look into.
	Hidden []string
	// Websites are those that the agent itself needs, also when its commands have no internet: its model and its login.
	Websites []string
	// Connects says that the agent itself connects to CloudReady, and not Outpost for it.
	Connects bool
	// Refused hears of each website that was refused, once. It must not wait for anything.
	Refused func(filter.Refusal)
	// Gate hears of each command before it runs, for an agent that Outpost has no code for. It has to ask Agent.Gate.
	Gate func(context.Context, sandbox.Command) sandbox.Answer
	// Instead is what the person can do when Path is a script for a shell.
	Instead string
}

func (k *Keeper) self() (string, error) {
	if k.Self != "" {
		return k.Self, nil
	}
	return os.Executable()
}

// Enter makes all that is around the agent: its box when it has one, its window and the way to its browser. `own` is a folder that only the agent reads.
// After it, Start starts the agent. `end` ends it with all that it started, and can be called more than once.
func (a *Agent) Enter(work string, p Program) (own string, end func(), err error) {
	dir := filepath.Join(work, "box")
	own = filepath.Join(dir, "agent")
	a.closing = []func(){a.noHelpers}
	over := func() {
		for _, f := range a.closing {
			f()
		}
	}
	defer func() {
		if err != nil {
			over()
		}
	}()
	if a.Job.Sandbox == protocol.SandboxOn {
		a.closing = append(a.closing, func() {
			for _, f := range a.Filters {
				f.Close()
			}
		})
		a.entered = make(chan struct{})
		if a.Box, err = a.makeBox(dir, p); err != nil {
			close(a.entered)
			return "", nil, NoBox(err)
		}
		close(a.entered)
		a.closing = append(a.closing, func() { a.Box.Close() })
		if a.Page != nil && len(a.Box.Ports()) > 0 {
			a.Page.Attach(a.Box)
			a.closing = append([]func(){a.Page.Detach}, a.closing...)
		} else {
			a.Page = nil
		}
		a.Shared, a.Seen = filepath.Join(dir, "tmp"), filepath.Join(dir, "tmp")
		if runtime.GOOS == "linux" {
			a.Seen = "/tmp" // so it is called in there
		}
	} else {
		a.Page = nil
		a.Shared, a.Seen = filepath.Join(work, "shared"), filepath.Join(work, "shared")
		// What a program before this one got, whose names come again. With the sandbox its folder is new each time
		if err := os.RemoveAll(a.Shared); err != nil {
			return "", nil, err
		}
		for _, d := range []string{own, a.Shared} {
			if err := os.MkdirAll(d, 0o700); err != nil {
				return "", nil, err
			}
		}
	}
	if a.Remotes != nil {
		a.deployEnv = a.deploymentRelay()
	}
	if a.Browsing != nil {
		detach, err := a.Browsing.Attach(a.Box)
		if err != nil {
			return "", nil, err
		}
		a.closing = append(a.closing, detach)
	}
	return own, over, nil
}

// Place says whether a file is in the folder of the agent, or in a temporary one of its own. It says nothing about the permission for files.
func (a *Agent) Place(path string) Verdict {
	_, v := a.file(path, false)
	return v
}

// Streams are those of an agent.
type Streams struct {
	In, Out *os.File
	Err     io.Writer
}

// Start starts the agent where Enter made its place. With an error, all of that has to be ended by the caller.
func (a *Agent) Start(argv, env []string, with Streams) (*exec.Cmd, error) {
	self, err := a.Keeper.self()
	if err != nil {
		return nil, err
	}
	// The box on Linux ends everything by itself. Elsewhere something has to be in between
	holding := a.Box == nil || a.Box.Limits().AgentOutside
	if holding {
		argv = hold.Around(self, argv)
	}
	var cmd *exec.Cmd
	if a.Box != nil {
		cmd = a.Box.Agent(argv...)
	} else {
		cmd = exec.Command(argv[0], argv[1:]...)
		cmd.Dir = a.Job.Project
		cmd.Env = append(remote.Environment(), a.OfGit()...)
	}
	cmd.Env = append(append(cmd.Env, env...), a.deployEnv...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = with.In, with.Out, with.Err
	cmd.WaitDelay = 2 * time.Second // when something still has the pipe
	var held *hold.Held
	if holding {
		if held, err = hold.Prepare(cmd); err != nil {
			return nil, err
		}
		a.closing = append([]func(){held.End}, a.closing...)
	}
	a.place = a.Keeper.Memory.Enter(a.Job.Start)
	a.closing = append(a.closing, a.place.Left) // after all that ends it
	a.place.Into(cmd)
	if a.Box != nil {
		err = a.Box.Start(cmd)
	} else {
		err = cmd.Start()
	}
	a.place.Started(cmd)
	if err != nil {
		if a.Box != nil {
			err = NoBox(err)
		}
		return nil, err
	}
	if held != nil {
		if err = held.Started(cmd); err != nil {
			cmd.Process.Kill()
			cmd.Wait()
			return nil, err
		}
	}
	return cmd, nil
}

// OfGit are variables with settings of git for an agent without the sandbox. The sandbox has its own.
func (a *Agent) OfGit() []string {
	if a.Box != nil || !a.noHooks() {
		return nil
	}
	return []string{"GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=core.hooksPath", "GIT_CONFIG_VALUE_0=" + os.DevNull}
}

// scriptForShell says whether a shell runs this program. On Linux, a shell in the sandbox is where the commands are, and has nothing of the agent.
func scriptForShell(program string) bool {
	if runtime.GOOS != "linux" {
		return false
	}
	file, err := os.Open(program)
	if err != nil {
		return false
	}
	defer file.Close()
	data := make([]byte, 200)
	n, _ := io.ReadFull(file, data)
	line, _, _ := strings.Cut(string(data[:n]), "\n")
	return strings.HasPrefix(line, "#!") && strings.HasSuffix(strings.TrimSpace(line), "sh")
}

// Local is the port of a CloudReady on this computer, which the box would keep closed. 0 when it is elsewhere.
func Local(address string) int {
	u, err := url.Parse(address)
	if err != nil {
		return 0
	}
	if ip := net.ParseIP(u.Hostname()); u.Hostname() != "localhost" && (ip == nil || !ip.IsLoopback()) {
		return 0
	}
	port, _ := strconv.Atoi(cmp.Or(u.Port(), map[string]string{"http": "80", "https": "443"}[u.Scheme]))
	return port
}

// Reachable is the address of a chat as it works in the box. A port of this computer is open there on both of its own addresses, and a server often only
// answers on one of them. Not every agent tries the other one then.
func (a *Agent) Reachable(address string) string {
	u, err := url.Parse(address)
	if err != nil || !a.Direct || u.Hostname() != "localhost" {
		return address
	}
	c, err := net.DialTimeout("tcp", net.JoinHostPort("localhost", strconv.Itoa(Local(address))), 2*time.Second)
	if err != nil {
		return address
	}
	defer c.Close()
	u.Host = c.RemoteAddr().String()
	return u.String()
}

// NoBox is why an agent without its sandbox doesn't start.
func NoBox(err error) error { return &agents.Failure{Reason: protocol.NoSandbox, Err: err} }

func (a *Agent) makeBox(dir string, p Program) (sandbox.Box, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	self, err := a.Keeper.self()
	if err != nil {
		return nil, err
	}
	if scriptForShell(p.Path) {
		return nil, fmt.Errorf("%s is a script for a shell, which would be without its login in the sandbox. %s", p.Path, p.Instead)
	}
	there := func(paths ...string) (found []string) {
		for _, path := range paths {
			all := []string{filepath.Join(home, path)}
			if folder, ok := strings.CutSuffix(path, "/*"); ok {
				inside, _ := os.ReadDir(filepath.Join(home, folder)) // without it, there is nothing to give
				all = nil
				for _, one := range inside {
					all = append(all, filepath.Join(home, folder, one.Name()))
				}
			}
			for _, path := range all {
				if info, err := os.Lstat(path); err == nil && info.Mode()&os.ModeSymlink == 0 {
					found = append(found, path)
				}
			}
		}
		return found
	}
	c := sandbox.Config{
		Dir: dir, Folder: a.Job.Folder, Start: a.Job.Project, Found: a.Found, Internet: sandbox.Never, Ports: ports, Protect: slices.Concat(Protect, a.Job.Protect), Helper: self,
		Programs: append(append(sandbox.Programs(), p.Path), p.More...), Agent: there(p.Files...), AgentRead: there(p.ReadOnly...), AgentHidden: there(p.Hidden...),
		Graphics: a.Job.Settings.Graphics == protocol.Allow, NoHooks: a.noHooks(),
	}
	if a.Remotes != nil {
		if runtime.GOOS == "linux" {
			c.Env = append(c.Env, deployRelayEnv(sandbox.CommandHelper, "/tmp")...)
		} else {
			// Keep the managed marker where there is no relay for sandboxed commands.
			c.Env = append(c.Env, deployRelayEnv(self, "")...)
		}
	}
	a.owns = append(slices.Clone(c.Agent), c.AgentRead...)
	if !listens(a.Job) {
		if p.Gate == nil {
			return nil, fmt.Errorf("nothing looks at the commands of %s", a.Job.Kind.Name)
		}
		c.Gate = p.Gate
	}
	c.Careful = a.Job.Settings.Permissions.Commands != protocol.Allow || a.Job.Settings.Permissions.Commit != protocol.Allow
	// Commands can change files too. Where the agent itself is outside of the sandbox, nothing holds them back
	if a.Job.Settings.Permissions.Edit == protocol.Never && (c.Gate != nil || !sandbox.LimitsHere().AgentOutside) {
		c.ReadOnly = true
	}
	// Everything else is Never. With a list, New refuses to go on without both filters
	if is := a.Job.Settings.Permissions.Internet; is == protocol.Allow {
		c.Internet = sandbox.Allow
		if p.Connects {
			c.Local = Local(a.Job.Address)
		}
		a.Direct = c.Local > 0
	} else {
		allowed := func(string) bool { return false }
		if is == protocol.Listed {
			allowed = a.Keeper.Store.Allows()
		}
		server := a.Job.Settings.Server
		if !p.Connects {
			server = ""
		}
		commands, itself := filter.ForAgent(allowed, p.Websites, server, p.Refused)
		a.Filters = []*filter.Filter{commands, itself}
		c.Own = itself // it only reaches its model, its login, CloudReady and what is on the list
		if is == protocol.Listed {
			c.Internet, c.Way = sandbox.Listed, commands
		}
	}
	switch a.Job.Settings.Permissions.Deploy {
	case protocol.Allow:
		c.Open.Read = a.Job.Logins
	case protocol.Ask:
		c.Once.Read = a.Job.Logins
	}
	if a.Browsing != nil {
		c.Browser = a.Browsing.Browser
	}
	if c.Docker, err = a.Keeper.docker.of(a.Job); err != nil {
		a.Host.Log("The agent has no Docker: %v", err)
	}
	return sandbox.New(c)
}

// Itself is this program, as the agent can start it where Enter made its place.
func (a *Agent) Itself() (string, error) {
	if a.Box != nil && !a.Box.Limits().AgentOutside {
		return a.Box.Self(), nil
	}
	return a.Keeper.self()
}
