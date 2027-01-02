package keep

import (
	"context"
	"runtime"
	"slices"
	"strings"

	"github.com/oknormal/cloudready-outpost/internal/commands"
	"github.com/oknormal/cloudready-outpost/internal/paths"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/sandbox"
)

// Claude Code asks Outpost about each command. Others may ask or not, and may say anything. In the sandbox their shells and git wait at a gate, so there it
// doesn't depend on them. Without the sandbox there is only what they ask.

// yes is what somebody allowed when the agent asked, for the one time that the gate sees it.
type yes struct {
	command, folder string
	verdict         Verdict
}

// shellOf is how a command is read that comes with this program.
func shellOf(program string) Shell {
	switch program {
	case "pwsh", "powershell":
		return PowerShell
	case "cmd":
		return Either
	}
	return Bash
}

// with is a command as the person sees it with variables, each as NAME=value.
func (s Shell) with(set []string, command string) string {
	if len(set) == 0 {
		return command
	}
	if s == Bash {
		return commands.Having(set, command)
	}
	var b strings.Builder
	for _, e := range set {
		name, value, _ := strings.Cut(e, "=")
		if s == PowerShell {
			b.WriteString("$env:" + name + " = '" + strings.ReplaceAll(value, "'", "''") + "'; ")
		} else {
			b.WriteString(`set "` + name + "=" + value + `" & `)
		}
	}
	return b.String() + command
}

// usual is how a command is read when the agent only tells of it.
func usual() Shell {
	if runtime.GOOS == "windows" { // it can have any of them there
		return Either
	}
	return Bash
}

// Asked is what an agent asks itself before it runs a command, in this folder or, without one, in that of the project. A yes also counts at the gate, once and
// for exactly this command there, so that nobody is asked twice. `set` are the variables that it sets for it and that count, as NAME=value.
func (a *Agent) Asked(ctx context.Context, command, folder string, set ...string) Verdict {
	if folder = a.at(folder); folder == "" {
		return No("This is outside of your folder, %s. When the work needs it, say so.", a.Job.Folder)
	}
	v := a.command(ctx, usual(), command, folder, false, false, set...)
	if v.Allow && v.asked && a.Box != nil {
		a.mu.Lock()
		a.yeses = append(a.yeses, yes{Bash.with(set, strings.TrimSpace(command)), folder, v})
		a.mu.Unlock()
	}
	return v
}

// at is a folder without links, in which a command may be shown to run. It is empty when that isn't one of the agent.
func (a *Agent) at(folder string) string {
	if folder == "" {
		return a.Project.Now()
	}
	folder, clear := Where(a.Project.Now(), folder)
	if !clear {
		return ""
	}
	if a.Box == nil && !a.Job.Anywhere() && !paths.Inside(a.Job.Folder, folder) {
		return ""
	}
	return folder
}

// Forget takes back what was allowed and never came to the gate, such as at the end of a turn.
func (a *Agent) Forget() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.yeses = nil
}

// Gate says whether a shell or git may start in the sandbox.
func (a *Agent) Gate(ctx context.Context, is sandbox.Command) sandbox.Answer {
	if len(is.Argv) == 0 {
		return sandbox.Answer{}
	}
	if a.entered != nil {
		select {
		case <-a.entered:
		case <-ctx.Done():
			return sandbox.Answer{}
		}
	}
	is.Argv[0], is.Folder = commands.Named(is.Argv[0]), Resolved(is.Folder)
	all := strings.Join(is.Argv, " ")
	var quiet, set []string
	for _, e := range is.Set {
		if sandbox.Reaches(e, all) {
			set = append(set, e)
		} else if sandbox.Quiet(e, all) {
			quiet = append(quiet, e)
		}
	}
	is.Set = set
	slices.Sort(is.Set)
	v := a.gate(ctx, is)
	if !v.Allow && ctx.Err() == nil {
		text, _ := commands.Written(is.Argv)
		a.Host.Log("Refused a command: %s (%s)", v.Why, text)
	}
	return sandbox.Answer{Allow: v.Allow, Run: v.Run, Why: v.Why, Set: append(quiet, is.Set...)}
}

func (a *Agent) gate(ctx context.Context, is sandbox.Command) Verdict {
	may, shell := a.Host.May().Permissions, shellOf(is.Argv[0])
	a.UsesPowerShell(shell == PowerShell)
	text, ok := commands.Started(is.Argv)
	if !ok {
		if may.Commands == protocol.Allow && may.Commit == protocol.Allow && may.Deploy == protocol.Allow && !a.filesTaken() {
			return Verdict{Allow: true}
		}
		return No("Each command has to be looked at, so it has to come with the shell, such as bash -c \"ls\". This shell would read it from its input, where nobody sees it.")
	}
	text = strings.TrimSpace(text)
	key := Bash.with(is.Set, text)
	a.mu.Lock()
	i := slices.IndexFunc(a.yeses, func(y yes) bool { return y.command == key && y.folder == is.Folder })
	var v Verdict
	if i >= 0 {
		v = a.yeses[i].verdict
		a.yeses = slices.Delete(a.yeses, i, i+1)
	}
	a.mu.Unlock()
	if i < 0 {
		own, odd := a.itsOwn(is)
		if own && may.Commands != protocol.Never {
			return Verdict{Allow: true}
		}
		return a.command(ctx, shell, text, is.Folder, false, odd, is.Set...)
	}
	for of, now := range a.required(shell.look(text), false) { // it can have been taken away since
		if now == protocol.Never {
			return a.NotAllowed(label(of))
		}
	}
	return v
}

// itsOwn says that the program of the agent looks after itself, and that this isn't a command of its model, which comes with a shell: it starts git, and that only
// reads in a repository whose settings nobody could change, or keeps its files in a folder of the agent. Commands don't have that one, so nothing can come of it.
// Some do this before each turn. Or it looks which system this is. It is `odd` when git starts in a repository that wasn't there before: its settings can name any
// program.
func (a *Agent) itsOwn(is sandbox.Command) (own, odd bool) {
	if commands.Facts(is.Argv) {
		return len(is.Set) == 0, false
	}
	in, git, reads, ok := commands.Git(is.Argv)
	if !ok {
		return false, false // the text says so
	}
	others := 0
	for _, e := range is.Set {
		if name, value, _ := strings.Cut(e, "="); !strings.EqualFold(name, "GIT_DIR") {
			others++
		} else if git == "" {
			git = value
		}
	}
	folder, clear := Where(is.Folder, in)
	if git != "" && clear {
		if git, clear = Where(folder, git); clear && slices.ContainsFunc(a.owns, func(own string) bool { return paths.Inside(Resolved(own), git) }) {
			return true, false
		}
	}
	if !clear {
		return false, true
	}
	place, err := a.Found.Of(folder)
	known := err == nil && (git == "" || git == place.Git || git == place.Common) || git == "" && a.Found.None(folder)
	return known && reads && others == 0, !known
}
