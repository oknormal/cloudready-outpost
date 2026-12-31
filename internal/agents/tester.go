package agents

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"

	"github.com/oknormal/cloudready-outpost/internal/known"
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

// TestCheck is one observed check. State is pending, active, passed, queued, asked, blocked, failed,
// unsupported (the protocol has no way to try it), or unknown (not demonstrated).
// Detail explains an outcome; merely moving on never counts as passing.
type TestCheck struct {
	Commands []CommandCheck `json:"commands,omitempty"`
	ID       string         `json:"id"`
	Label    string         `json:"label"`
	State    string         `json:"state"`
	Detail   string         `json:"detail,omitempty"`
}

// Check reports an observation without requiring a desktop consumer.
func (j Job) Check(id, label, state, detail string) {
	if j.TestCheck != nil {
		j.TestCheck(TestCheck{ID: id, Label: label, State: state, Detail: detail})
	}
}

// Found is what a test shows.
type Found struct {
	Version string // as the agent says it
	Can     protocol.Can
	// Refused are websites that it wanted and didn't get, with "Only these websites".
	Refused []string
	// Way is another one than the agent was added with, when that turned out to be right, with how it takes a message. Otherwise it is empty.
	Way     settings.Way
	Message settings.Message
}

// Unfit says why nothing can be done with a command.
type Unfit struct {
	// Terminal says that it wants one. Otherwise it only doesn't answer as it should.
	Terminal bool
	// Said is what it wrote.
	Said string
	// Way is what was tried last. With settings.WayReplies it doesn't answer a message either.
	Way settings.Way
}

func (u *Unfit) Error() string {
	if u.Terminal {
		return "it wants a terminal: " + u.Said
	}
	if u.Way == settings.WayReplies {
		return "it doesn't print an answer to a message: " + u.Said
	}
	return "it doesn't answer as the Agent Client Protocol says: " + u.Said
}

// Test is that of the one that talks to this agent. A command that nobody tested before and that doesn't speak the Agent Client Protocol can still be one that takes
// a message and prints the answer.
func (k Kinds) Test(ctx context.Context, job Job, doing func(string)) (Found, error) {
	runner, err := k.of(job)
	if err != nil {
		return Found{Can: settings.Untried()}, err
	}
	tester, ok := runner.(Tester)
	if !ok {
		return Found{Can: settings.Untried()}, &Failure{Reason: protocol.Other, Err: fmt.Errorf("there is no test for %s", job.Kind.Name)}
	}
	found, err := tester.Test(ctx, job, doing)
	var unfit *Unfit
	replies, can := k.Ways[settings.WayReplies].(Tester)
	if !can || !errors.As(err, &unfit) || job.Kind.Way != settings.WayACP || job.Kind.Tested != nil || known.Speaks(job.Kind) {
		return found, err
	}
	doing(job.Kind.Name + " doesn't speak ACP with this command.")
	refused := found.Refused
	job.Kind.Way = settings.WayReplies
	found, err = replies.Test(ctx, job, doing)
	for _, site := range refused {
		if !slices.Contains(found.Refused, site) {
			found.Refused = append(found.Refused, site)
		}
	}
	return found, err
}

// Print is what a test of this agent is kept with: where its program is, and which one that is. It starts nothing.
func Print(kind settings.Kind, sandbox protocol.Sandbox) (settings.Tested, error) {
	program, err := known.Program(kind.Command[0])
	if err != nil {
		return settings.Tested{}, err
	}
	program, err = filepath.EvalSymlinks(program)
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

// BeginChecks starts the same checklist for every tested connector.
func (job Job) BeginChecks() {
	for _, c := range []struct{ id, label string }{
		{"start", "Start the agent"}, {"tools", "Use CloudReady tools"}, {"command", "Command access"}, {"edit", "File editing"}, {"limit", "Report usage limit resets"}, {"steer", "Accepts message steering"}, {"resume", "Continue after a restart"},
	} {
		job.Check(c.id, c.label, "pending", "")
	}
}

type CommandCheck struct {
	Label      string `json:"label"`
	State      string `json:"state"`
	PolicyOnly bool   `json:"policyOnly,omitempty"`
}
