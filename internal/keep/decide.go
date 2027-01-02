package keep

import (
	"cmp"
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
	asked  bool // somebody said yes to this very command
}

func No(format string, values ...any) Verdict { return Verdict{Why: fmt.Sprintf(format, values...)} }

const (
	never  = "The person doesn't allow this on their computer (%s), and can change that in Outpost. Don't get around it. Say what you couldn't do, and go on with the rest."
	never2 = "Who runs this computer doesn't allow this to agents of this product (%s). Don't get around it. Say what you couldn't do, and go on with the rest."
)

// NotAllowed is the answer when a permission says Never.
func (a *Agent) NotAllowed(what string) Verdict { return notAllowed(a.Job, what) }

func notAllowed(job agents.Job, what string) Verdict {
	if job.By != "" {
		return No(never2, what)
	}
	return No(never, what)
}

// Protect is what nobody can change in a project, because the agents of the person run what it says, outside of the sandbox. This is for their own Claude Code, and
// Job.Protect has it for others that they have.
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
		return No("%s couldn't be asked, so it didn't run. Go on with the rest, and try this once more later.", who)
	case !said.Allow:
		return No("%s said no. Don't do it in another way. Go on without it, or ask what you should do instead.", who)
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

// Command says whether the agent may run a command in the folder that it was started in. With `alone`, it can't get a login, because what runs it has another
// purpose.
func (a *Agent) Command(ctx context.Context, shell Shell, command string, alone bool) Verdict {
	return a.command(ctx, shell, command, a.Job.Project, alone, false)
}

// command is Command in a folder, when that isn't the one of the project, and with variables that the agent set for it, as NAME=value. Somebody has to see these.
// It is `odd` when more can come of it than its text says.
func (a *Agent) command(ctx context.Context, shell Shell, command, folder string, alone, odd bool, set ...string) Verdict {
	if strings.TrimSpace(command) == "" {
		return No("There is no command in it.")
	}
	asked := command
	if len(set) == 0 && a.wasHanded(command) {
		return Verdict{Allow: true}
	}
	names, command, why := loginsFor(command)
	if why != "" {
		return No("%s", why)
	}
	f := shell.look(command)
	f.Other = f.Other || odd
	if len(set) > 0 {
		if names != nil {
			return No("A command with a login can't have variables from outside of its text. Write them into the command.")
		}
		f.Other = true
	}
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
	if a.changesOutpost(f, cmp.Or(folder, a.Project.Now())) {
		return No("Only the person changes Outpost and its settings. Say in the chat what they would have to change.")
	}
	is := a.required(f, names != nil)
	if is[protocol.AskedEdit] == protocol.Never {
		return No("Who runs this computer doesn't let you change files any more, and your sandbox was made before that. Until you are restarted, you can only run commands that read. Say in the chat what you couldn't do.")
	}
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
		v := a.withLogins(ctx, alone, names, command, f, reasons)
		v.asked = v.Allow
		return v
	}
	// One question for all of it, about what matters most: the person sees the whole command
	logins, wasAsked := false, false
	if i := slices.IndexFunc(order, func(of protocol.Asked) bool { return is[of] == protocol.Ask }); i >= 0 {
		v := a.Permitted(ctx, order[i], shell.with(set, command), cmp.Or(folder, a.Project.Now()), reasons...)
		if !v.Allow {
			return v
		}
		if !maps.Equal(is, a.required(f, false)) { // something else that it needs was taken away while it was asked
			return a.command(ctx, shell, asked, folder, alone, odd, set...)
		}
		logins, wasAsked = v.Logins, true
	}
	if f.Deploy && a.Box != nil && is[protocol.AskedDeploy] == protocol.Ask && logins && len(a.Job.Logins) > 0 {
		once, err := a.Box.Once(command)
		if err != nil {
			a.Host.Log("The login couldn't be opened for a command: %v", err)
			return No("The login for this couldn't be opened, so it didn't run. Why is in the log of Outpost on the computer. Say so.")
		}
		return Verdict{Allow: true, Run: once, asked: true}
	}
	return Verdict{Allow: true, asked: wasAsked}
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
	if f.Work && p.Commit != protocol.Allow || f.Files && p.Edit != protocol.Allow { // is a part of making commits, and changes files otherwise
		is[protocol.AskedCommands] = p.Commands
	}
	if (f.Commit || f.Work) && !a.noHooks() { // these start programs of the project. It only matters when commands were taken away since the start
		is[protocol.AskedCommands] = p.Commands
	}
	if f.Read && (a.Box == nil || p.Edit != protocol.Allow) { // without the sandbox, it could read everything
		is[protocol.AskedCommands] = p.Commands
	}
	if f.Deploy || logins {
		is[protocol.AskedDeploy] = p.Deploy
	}
	if (f.Other || f.Commit || f.Work || f.Deploy || logins) && a.filesTaken() {
		is[protocol.AskedEdit] = p.Edit
	}
	return is
}

// noHooks says that Git starts no hooks for this agent. They are programs that it can write, so a commit could run anything.
func (a *Agent) noHooks() bool { return a.Job.Settings.Permissions.Commands != protocol.Allow }

// filesTaken says that the agent may not change files any more, and that its sandbox doesn't hold that: it was made when the agent started, with the folder for
// writing.
func (a *Agent) filesTaken() bool {
	return a.Box != nil && a.Host.May().Permissions.Edit == protocol.Never && a.Job.Settings.Permissions.Edit != protocol.Never
}

// File says whether the agent may open a file with a tool of its own, or with `change` write it.
func (a *Agent) File(ctx context.Context, path string, change bool) Verdict {
	return a.Files(ctx, []string{path}, change)
}

// Files is File for several at once, with one question for all of them.
func (a *Agent) Files(ctx context.Context, paths []string, change bool) Verdict {
	var ask []string
	for _, path := range paths {
		path, v := a.file(path, change)
		if !v.Allow {
			return v
		}
		if path != "" && !slices.Contains(ask, path) {
			ask = append(ask, path)
		}
	}
	if len(ask) == 0 {
		return Verdict{Allow: true}
	}
	return a.Permitted(ctx, protocol.AskedEdit, strings.Join(ask, "\n"), a.Project.Now())
}

// file says whether one of them may be opened at all. Then it depends on the permission when there is something to `ask`.
func (a *Agent) file(path string, change bool) (ask string, v Verdict) {
	yes := Verdict{Allow: true}
	if path == "" {
		return "", No("It isn't clear which file this is about.")
	}
	asked := path
	if !filepath.IsAbs(asked) {
		asked = a.Project.Now() + "/" + asked
	}
	path, clear := Where(a.Project.Now(), path)
	if !clear {
		return "", No("It isn't clear which file this is about. Use the path that it leads to.")
	}
	if a.linked(asked) || a.linked(path) {
		return "", No("%s goes through a link in /tmp. Use the path that it leads to.", asked)
	}
	// On Windows, the temporary folder of a sandboxed agent is beside the settings of Outpost, and it reads what it wrote there
	if runtime.GOOS == "windows" && a.Box != nil && Within(path, Resolved(a.Shared)) {
		return "", yes
	}
	if repositories.In(path, Resolved(a.Keeper.Store.Folder)) {
		return "", No("The settings of Outpost are closed for agents. When one is in your way, say which.")
	}
	held := a.Box != nil && slices.ContainsFunc(a.Box.Held(), func(p string) bool { return strings.EqualFold(joined.Replace(p), joined.Replace(path)) })
	if change && (held || Protected(path, a.Job.Protect...)) {
		return "", No("Agents can't change %s, because the person's own programs run what is in it. Tell them what you would change.", path)
	}
	if Within(path, a.Job.Folder) {
		of := a.Host.May().Permissions.Edit
		if of == protocol.Ask && !change { // only changes are asked about
			return "", yes
		}
		return settings.Show(path), yes
	}
	home, err := os.UserHomeDir()
	if a.Box != nil && !a.Box.Limits().AgentOutside && Within(path, "/tmp") && err == nil && !Within(path, Resolved(home)) { // which is one of its own
		return "", yes
	}
	if a.Job.Anywhere() {
		if !change && a.Host.May().Permissions.Edit == protocol.Ask {
			return "", yes
		}
		return settings.Show(path), yes
	}
	return "", No("This is outside of your folder, %s. When the work needs it, say so.", a.Job.Folder)
}

// linked says whether a path goes through a link in /tmp. On Linux that is a folder of its own in the sandbox of an agent, so Resolved doesn't see what is in
// it, and the program of the agent would follow the link to its login, which is open for it there.
func (a *Agent) linked(path string) bool {
	if runtime.GOOS != "linux" || a.Box == nil || a.Shared == "" {
		return false
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(a.Project.Now(), path)
	}
	cur := "/"
	pending := strings.Split(path, "/")
	hops := 0
	for len(pending) > 0 {
		part := pending[0]
		pending = pending[1:]
		if part == "" || part == "." {
			continue
		}
		if part == ".." {
			cur = filepath.Dir(cur)
			continue
		}
		next := filepath.Join(cur, part)
		rest, err := filepath.Rel("/tmp", next)
		inTmp := err == nil && filepath.IsLocal(rest) && rest != "."
		var info os.FileInfo
		disk := next
		if inTmp {
			disk = filepath.Join(a.Shared, rest)
			info, err = os.Lstat(disk)
			if errors.Is(err, os.ErrNotExist) {
				// Fall back to the host path when it doesn't exist in a.Shared (such as a test folder under /tmp).
				disk = next
				info, err = os.Lstat(disk)
				inTmp = false
			}
		} else {
			info, err = os.Lstat(disk)
		}
		if err == nil && info.Mode()&os.ModeSymlink != 0 {
			if inTmp {
				return true
			}
			hops++
			if hops > 40 {
				return true
			}
			target, err := os.Readlink(disk)
			if err != nil {
				return true
			}
			if filepath.IsAbs(target) {
				cur = "/"
			}
			pending = append(strings.Split(target, "/"), pending...)
			continue
		}
		cur = next
	}
	return false
}

// inRepository says that a file is in a folder that git takes for a repository, whatever that is called: a bare one, or where the ".git" of another folder
// leads. One that makes it a repository counts too.
func inRepository(path string) bool {
	for dir := filepath.Dir(path); ; dir = filepath.Dir(dir) {
		there := func(name string) bool {
			if rel, err := filepath.Rel(dir, path); err == nil {
				if top, _, _ := strings.Cut(filepath.ToSlash(rel), "/"); strings.EqualFold(top, name) {
					return true
				}
			}
			_, err := os.Lstat(filepath.Join(dir, name))
			return err == nil
		}
		if there("HEAD") && there("objects") && there("refs") {
			return true
		}
		// A worktree inside a bare repository has a .git file of its own, so the bare one above it doesn't hold its files.
		// A .git directory (such as from git init inside hooks/) isn't a worktree boundary.
		if info, err := os.Lstat(filepath.Join(dir, ".git")); err == nil && info.Mode().IsRegular() {
			return false
		}
		if dir == filepath.Dir(dir) {
			return false
		}
	}
}

// Protected says whether a file is one that runs something outside of the sandbox, in whichever project. Upper and lower case don't count, because they
// don't for some systems, and .GIT is .git there. Neither do letters that are joined: the disk of a Mac takes conﬁg for config.
func Protected(path string, more ...string) bool {
	parts := strings.Split(joined.Replace(filepath.ToSlash(path)), "/")
	for i, part := range parts {
		if runtime.GOOS == "windows" { // where ".git." and ".git::$INDEX_ALLOCATION" are .git too
			part, _, _ = strings.Cut(part, ":")
			parts[i] = strings.TrimRight(part, ". ")
		}
		if strings.EqualFold(parts[i], ".git") {
			return true
		}
	}
	if inRepository(path) {
		return true
	}
	return slices.ContainsFunc(slices.Concat(Protect, more), func(name string) bool { // or what is in it, when it is a folder
		n := strings.Count(name, "/") + 1
		for i := range len(parts) - n + 1 {
			if strings.EqualFold(strings.Join(parts[i:i+n], "/"), name) {
				return true
			}
		}
		return false
	})
}

// joined has all letters that count as several. EqualFold knows the other ways to write one, such as ſ for s.
var joined = strings.NewReplacer("\ufb00", "ff", "\ufb01", "fi", "\ufb02", "fl", "\ufb03", "ffi", "\ufb04", "ffl", "\u00df", "ss", "\u1e9e", "ss", "\ufb05", "st", "\ufb06", "st")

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

// Where gives what a path names from this folder, without links. It isn't clear when it goes through a link and up again: some programs go by its text there, and
// others go up from where the link leads.
func Where(folder, path string) (to string, clear bool) {
	folder = Resolved(folder)
	to = Resolved(commands.In(folder, path))
	if runtime.GOOS == "windows" || !commands.Climbs(path) {
		return to, true
	}
	parts := strings.Split(path, "/")
	for i, part := range parts {
		if part != ".." {
			continue
		}
		up := strings.Join(parts[:i+1], "/")
		whole := up
		if !filepath.IsAbs(up) {
			whole = folder + "/" + up
		}
		if real, err := filepath.EvalSymlinks(whole); err == nil && real != Resolved(commands.In(folder, up)) {
			return "", false
		}
	}
	return to, true
}

func Within(path, folder string) bool {
	rel, err := filepath.Rel(folder, path)
	return err == nil && filepath.IsLocal(rel)
}
