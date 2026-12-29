package agents

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"

	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

// Tester finds out what an agent of this computer can do, by trying it.
type Tester interface {
	// Test starts the agent of this Job as Run would, but for no chat and in an empty folder. It comes with what the person has set for that agent themselves.
	// `doing` hears what is tried now, for the person.
	//
	// An *Unfit says that the agent can't be used with this command, and a *Failure is as for Run. Found is right with an error too, as far as it got.
	Test(ctx context.Context, job Job, doing func(string)) (Found, error)
}

// Found is what a test shows.
type Found struct {
	Version string // as the agent says it
	Can     protocol.Can
	// Refused are websites that it wanted and didn't get, with "Only these websites".
	Refused []string
}

// Unfit says why nothing can be done with a command.
type Unfit struct {
	// Terminal says that it wants one. Otherwise it only doesn't answer as it should.
	Terminal bool
	// Said is what it wrote.
	Said string
}

func (u *Unfit) Error() string {
	if u.Terminal {
		return "it wants a terminal: " + u.Said
	}
	return "it doesn't answer as the Agent Client Protocol says: " + u.Said
}

// Test is that of the one that talks to this agent.
func (k Kinds) Test(ctx context.Context, job Job, doing func(string)) (Found, error) {
	runner, err := k.of(job)
	if err != nil {
		return Found{Can: settings.Untried()}, err
	}
	tester, ok := runner.(Tester)
	if !ok {
		return Found{Can: settings.Untried()}, &Failure{Reason: protocol.Other, Err: fmt.Errorf("there is no test for %s", job.Kind.Name)}
	}
	return tester.Test(ctx, job, doing)
}

// Print is what a test of this agent is kept with: where its program is, and which one that is. It starts nothing.
func Print(kind settings.Kind, sandbox protocol.Sandbox) (settings.Tested, error) {
	program, err := filepath.EvalSymlinks(kind.Command[0])
	if err != nil {
		return settings.Tested{}, err
	}
	info, err := os.Stat(program)
	if err != nil {
		return settings.Tested{}, err
	}
	is := settings.Tested{Program: program, Sandbox: sandbox, Print: fmt.Sprintf("%d %d", info.Size(), info.ModTime().UnixNano())}
	// The first file of a package often stays as it is when all others change
	for dir, up := filepath.Dir(program), 0; up < 4 && dir != filepath.Dir(dir); dir, up = filepath.Dir(dir), up+1 {
		if info, err := os.Stat(filepath.Join(dir, "package.json")); err == nil {
			is.Print += fmt.Sprintf(" %d %d", info.Size(), info.ModTime().UnixNano())
			break
		}
	}
	return is, nil
}

var version = regexp.MustCompile(`\d[\w.+-]*`)

// Elsewhere says that the program isn't where an update of it would be, so it can be anything. The folder of an update has another number in it, and nothing else.
func Elsewhere(before, now settings.Tested) bool {
	return version.ReplaceAllString(before.Program, "0") != version.ReplaceAllString(now.Program, "0")
}
