package keep

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/commands"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/repositories"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

// Verdict is the answer to what an agent wants to do. The zero value is a no.
type Verdict struct {
	Allow bool
	Run   string // of a command: what runs in place of it, when it isn't empty
	Why   string // for the agent, when it is a no
	// Logins says that a command which was asked about can get the logins for deploying.
	Logins bool
}

func No(format string, values ...any) Verdict { return Verdict{Why: fmt.Sprintf(format, values...)} }

const (
	never  = "The person doesn't allow this on their computer (%s). Don't look for another way. Say in the chat what you couldn't do."
	never2 = "Who runs this computer doesn't allow this to agents of others (%s). Don't look for another way. Say in the chat what you couldn't do."
)

// NotAllowed is the answer when a permission says Never.
func (a *Agent) NotAllowed(what string) Verdict {
	if a.Job.By != "" {
		return No(never2, what)
	}
	return No(never, what)
}

// Protect is what nobody can change in a project, because the agents of the person run what it says, outside of the sandbox: here that is their own Claude Code.
var Protect = []string{".claude/settings.json", ".claude/settings.local.json", ".mcp.json"}

// Permitted goes by one permission, and asks the person when that is Ask. The answer is for this one time.
func (a *Agent) Permitted(ctx context.Context, of protocol.Asked, exact, folder string, why ...protocol.Why) Verdict {
	may, name := a.Host.May(), label(of)
	switch may.Of(of) {
	case protocol.Allow:
		return Verdict{Allow: true}
	case protocol.Ask:
		who := "The person"
		if agents.AsksRunner(a.Job.By, may, of) {
			who = runs
		}
		said, err := a.Host.Ask(ctx, of, exact, folder, why...)
		if errors.Is(err, agents.ErrNotAllowed) {
			return a.NotAllowed(name)
		}
		return heard(who, said, err)
	}
	return a.NotAllowed(name)
}

const runs = "Who runs this computer"

// heard is what the agent gets to hear after a question.
func heard(who string, said agents.Answer, err error) Verdict {
	switch {
	case errors.Is(err, agents.ErrTooLong):
		return No("%s has to allow this, and it is too long to show them. Put it in a file in your folder, and run that.", who)
	case err != nil:
		return No("%s couldn't be asked.", who)
	case !said.Allow:
		return No("%s said no. Don't look for another way.", who)
	}
	return Verdict{Allow: true, Logins: said.Logins}
}

func label(of protocol.Asked) string {
	return map[protocol.Asked]string{
		protocol.AskedEdit: "read and edit files", protocol.AskedCommands: "run commands", protocol.AskedCommit: "create branches and commits",
		protocol.AskedPullRequest: "push branches and create pull requests", protocol.AskedPushMain: "push to main or master, and merge", protocol.AskedDeploy: "deploy",
	}[of]
}

// Shell is how a command of an agent is read.
type Shell int

const (
	Bash Shell = iota
	PowerShell
	// Either is one of them, and it isn't known which.
	Either
)

func (s Shell) look(command string) commands.Found {
	switch s {
	case PowerShell:
		return commands.LookPowerShell(command)
	case Either:
		return commands.LookEither(command)
	}
	return commands.Look(command)
}

// Command says whether the agent may run a command. With `alone`, it can't get a login, because what runs it has another purpose.
func (a *Agent) Command(ctx context.Context, shell Shell, command string, alone bool) Verdict {
	if strings.TrimSpace(command) == "" {
		return No("There is no command in it.")
	}
	asked := command
	if a.wasHanded(command) {
		return Verdict{Allow: true}
	}
	names, command, why := loginsFor(command)
	if why != "" {
		return No("%s", why)
	}
	f := shell.look(command)
	use := "Use the tool %s of " + Own + " for this. In a command it has no login."
	if a.Box == nil {
		use = "Use the tool %s of " + Own + " for this. It goes by what the person allows, and a command doesn't."
	}
	switch {
	case f.Push:
		return No(use, "push")
	case f.PullRequest:
		return No(use, "pull_request")
	case f.Merge:
		return No(use, "merge")
	}
	is := a.required(f, names != nil)
	order := []protocol.Asked{protocol.AskedDeploy, protocol.AskedCommands, protocol.AskedCommit}
	for _, of := range order {
		if now, needed := is[of]; needed && now != protocol.Allow && now != protocol.Ask {
			return a.NotAllowed(label(of))
		}
	}
	// The question says every permission that it is asked for, what matters most first
	var reasons []protocol.Why
	for _, of := range order {
		if is[of] == protocol.Ask {
			found := map[protocol.Asked][]string{protocol.AskedDeploy: f.Deploys, protocol.AskedCommit: f.Commits}[of]
			// What is all of the command says nothing next to it
			found = slices.DeleteFunc(slices.Clone(found), func(part string) bool { return part == strings.TrimSpace(command) })
			reasons = append(reasons, protocol.Why{Permission: of, Found: found[:min(len(found), protocol.MaxFound)]})
		}
	}
	if names != nil {
		return a.withLogins(ctx, alone, names, command, f, reasons)
	}
	// One question for all of it, about what matters most: the person sees the whole command
	logins := false
	if i := slices.IndexFunc(order, func(of protocol.Asked) bool { return is[of] == protocol.Ask }); i >= 0 {
		v := a.Permitted(ctx, order[i], command, a.Project.Now(), reasons...)
		if !v.Allow {
			return v
		}
		if !maps.Equal(is, a.required(f, false)) { // something else that it needs was taken away while it was asked
			return a.Command(ctx, shell, asked, alone)
		}
		logins = v.Logins
	}
	if f.Deploy && a.Box != nil && is[protocol.AskedDeploy] == protocol.Ask && logins && len(a.Job.Logins) > 0 {
		once, err := a.Box.Once(command)
		if err != nil {
			a.Host.Log("The login couldn't be opened for a command: %v", err)
			return No("The login for this couldn't be opened.")
		}
		return Verdict{Allow: true, Run: once}
	}
	return Verdict{Allow: true}
}

// required are the permissions that a command needs, as they are now. With `logins`, it is one that reads a login.
func (a *Agent) required(f commands.Found, logins bool) map[protocol.Asked]protocol.Permission {
	p := a.Host.May().Permissions
	is := map[protocol.Asked]protocol.Permission{}
	if f.Other || logins {
		is[protocol.AskedCommands] = p.Commands
	}
	if f.Commit {
		is[protocol.AskedCommit] = p.Commit
	}
	if f.Work && p.Commit != protocol.Allow { // is a part of making commits, and changes files otherwise
		is[protocol.AskedCommands] = p.Commands
	}
	if f.Read && (a.Box == nil || p.Edit != protocol.Allow) { // without the sandbox, it could read everything
		is[protocol.AskedCommands] = p.Commands
	}
	if f.Deploy || logins {
		is[protocol.AskedDeploy] = p.Deploy
	}
	return is
}

// File says whether the agent may open a file with a tool of its own, or with `change` write it.
func (a *Agent) File(ctx context.Context, path string, change bool) Verdict {
	if path == "" {
		return No("It isn't clear which file this is about.")
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(a.Job.Project, path)
	}
	path = Resolved(filepath.Clean(path))
	// On Windows, the temporary folder of a sandboxed agent is beside the settings of Outpost, and it reads what it wrote there
	if runtime.GOOS == "windows" && a.Box != nil && Within(path, Resolved(a.Shared)) {
		return Verdict{Allow: true}
	}
	if repositories.In(path, Resolved(a.Keeper.Store.Folder)) {
		return No("The settings of Outpost are closed for agents.")
	}
	if change && Protected(path) {
		return No("Agents can't change %s, because the person's own programs run what is in it. Tell them what you would change.", path)
	}
	if Within(path, a.Job.Folder) {
		of := a.Host.May().Permissions.Edit
		if of == protocol.Ask && !change { // only changes are asked about
			return Verdict{Allow: true}
		}
		return a.Permitted(ctx, protocol.AskedEdit, settings.Show(path), a.Project.Now())
	}
	home, err := os.UserHomeDir()
	if a.Box != nil && !a.Box.Limits().AgentOutside && Within(path, "/tmp") && err == nil && !Within(path, Resolved(home)) { // which is one of its own
		return Verdict{Allow: true}
	}
	if a.Job.Anywhere() {
		if !change && a.Host.May().Permissions.Edit == protocol.Ask {
			return Verdict{Allow: true}
		}
		return a.Permitted(ctx, protocol.AskedEdit, settings.Show(path), a.Project.Now())
	}
	return No("This is outside of your folder, %s.", a.Job.Folder)
}

// protected says whether a file is one that runs something outside of the sandbox, in whichever project. Upper and lower case don't count, because they
// don't for some systems, and .GIT is .git there.
func Protected(path string) bool {
	parts := strings.Split(filepath.ToSlash(path), "/")
	for i, part := range parts {
		if runtime.GOOS == "windows" { // where ".git." and ".git::$INDEX_ALLOCATION" are .git too
			part, _, _ = strings.Cut(part, ":")
			parts[i] = strings.TrimRight(part, ". ")
		}
		if strings.EqualFold(parts[i], ".git") {
			return true
		}
	}
	return slices.ContainsFunc(Protect, func(name string) bool {
		n := strings.Count(name, "/") + 1
		return len(parts) >= n && strings.EqualFold(strings.Join(parts[len(parts)-n:], "/"), name)
	})
}

// resolved follows the links in a path, as far as it is there.
func Resolved(path string) string {
	if to, err := Followed(path); err == nil {
		return to
	}
	if above := filepath.Dir(path); above != path {
		// A junction of Windows counts as irregular
		if info, err := os.Lstat(path); err == nil && info.Mode()&(os.ModeSymlink|os.ModeIrregular) != 0 {
			return string(filepath.Separator) // a link to nowhere: a file would be made there, so it counts as outside
		}
		return filepath.Join(Resolved(above), filepath.Base(path))
	}
	return path
}

func Within(path, folder string) bool {
	rel, err := filepath.Rel(folder, path)
	return err == nil && filepath.IsLocal(rel)
}
