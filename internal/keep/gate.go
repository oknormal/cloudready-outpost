package keep

import (
	"context"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/oknormal/cloudready-outpost/internal/commands"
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

// withGit is a command with the variable that leads git to this folder.
func (s Shell) withGit(folder, command string) string {
	switch s {
	case PowerShell:
		return "$env:GIT_DIR = '" + strings.ReplaceAll(folder, "'", "''") + "'; " + command
	case Either:
		return `set "GIT_DIR=` + folder + `" & ` + command
	}
	return commands.Having([]string{"GIT_DIR=" + folder}, command)
}

// usual is how a command is read when the agent only tells of it.
func usual() Shell {
	if runtime.GOOS == "windows" { // it can have any of them there
		return Either
	}
	return Bash
}

// Asked is what an agent asks itself before it runs a command, in this folder or, without one, in that of the project. A yes also counts at the gate, once and
// for exactly this command there, so that nobody is asked twice.
func (a *Agent) Asked(ctx context.Context, command, folder string) Verdict {
	if folder = a.at(folder); folder == "" {
		return No("This is outside of your folder, %s.", a.Job.Folder)
	}
	v := a.command(ctx, usual(), command, folder, false)
	if v.Allow && v.asked && a.Box != nil {
		a.mu.Lock()
		a.yeses = append(a.yeses, yes{strings.TrimSpace(command), folder, v})
		a.mu.Unlock()
	}
	return v
}

// at is a folder without links, in which a command may be shown to run. It is empty when that isn't one of the agent.
func (a *Agent) at(folder string) string {
	if folder == "" {
		return a.Project.Now()
	}
	if !filepath.IsAbs(folder) {
		folder = filepath.Join(a.Project.Now(), folder)
	}
	folder = Resolved(filepath.Clean(folder))
	if a.Box == nil && !a.Job.Anywhere() && !Within(folder, a.Job.Folder) {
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
	<-a.entered
	v := a.gate(ctx, is)
	if !v.Allow && ctx.Err() == nil {
		text, _ := commands.Written(is.Argv)
		a.Host.Log("Refused a command: %s (%s)", v.Why, text)
	}
	return sandbox.Answer{Allow: v.Allow, Run: v.Run, Why: v.Why}
}

func (a *Agent) gate(ctx context.Context, is sandbox.Command) Verdict {
	may, shell := a.Host.May().Permissions, shellOf(is.Argv[0])
	a.UsesPowerShell(shell == PowerShell)
	text, ok := commands.Started(is.Argv)
	if !ok {
		if may.Commands == protocol.Allow && may.Commit == protocol.Allow && may.Deploy == protocol.Allow {
			return Verdict{Allow: true}
		}
		return No("Each command has to be looked at, so it has to come with the shell, such as bash -c \"ls\". This shell would read it from its input, where nobody sees it.")
	}
	if text = strings.TrimSpace(text); is.GitFolder != "" { // which can have settings of its own that start something
		text = shell.withGit(is.GitFolder, text)
	}
	a.mu.Lock()
	i := slices.IndexFunc(a.yeses, func(y yes) bool { return y.command == text && y.folder == is.Folder })
	var v Verdict
	if i >= 0 {
		v = a.yeses[i].verdict
		a.yeses = slices.Delete(a.yeses, i, i+1)
	}
	a.mu.Unlock()
	if i < 0 && may.Commands != protocol.Never && a.itsOwn(is) {
		return Verdict{Allow: true}
	}
	if i < 0 {
		return a.command(ctx, shell, text, is.Folder, false)
	}
	for of, now := range a.required(shell.look(text), false) { // it can have been taken away since
		if now == protocol.Never {
			return a.NotAllowed(label(of))
		}
	}
	return v
}

// itsOwn says that the program of the agent looks after itself, and that this isn't a command of its model, which comes with a shell: it starts git, and that only
// reads, or keeps its files in a folder of the agent. Commands don't have that one, so nothing can come of it. Some do this before each turn. Or it looks which
// system this is.
func (a *Agent) itsOwn(is sandbox.Command) bool {
	if commands.Facts(is.Argv) {
		return true
	}
	folder, reads, ok := commands.Git(is.Argv)
	if !ok {
		return false
	}
	if folder == "" {
		folder = is.GitFolder
	}
	if !filepath.IsAbs(folder) {
		folder = filepath.Join(is.Folder, folder)
	}
	folder = Resolved(filepath.Clean(folder))
	if reads && Within(folder, a.Job.Folder) { // nobody can change the settings of git there
		return true
	}
	return slices.ContainsFunc(a.owns, func(own string) bool { return Within(folder, Resolved(own)) })
}
