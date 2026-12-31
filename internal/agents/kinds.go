package agents

import (
	"context"
	"fmt"
	"runtime"
	"strings"

	"github.com/oknormal/cloudready-outpost/internal/known"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

// Kinds is a Runner for all agents of this computer: each goes to the one that talks to it.
type Kinds struct {
	// Own are for agents that Outpost has code for, by their id.
	Own map[string]Runner
	// Ways are for all others.
	Ways map[settings.Way]Runner
}

func (k Kinds) of(job Job) (Runner, error) {
	runner := k.Ways[job.Kind.Way]
	if job.Kind.ID == "" {
		return nil, &Failure{Reason: protocol.NoAgent, Err: fmt.Errorf("choose an enabled agent before starting work")}
	}
	if job.Kind.Way == settings.WayOwn {
		runner = k.Own[job.Kind.ID]
	}
	if runner == nil {
		return nil, &Failure{Reason: protocol.Other, Err: fmt.Errorf("this Outpost can't run %s, which has the way %q", job.Kind.Name, job.Kind.Way)}
	}
	// A catalog alone cannot attest session settings or descendants.
	// A runner that can preflight a policy owns its runtime checks too.
	if _, ok := runner.(Verifier); !ok && job.PolicyRequired() {
		return nil, PolicyUnsupported(job, "This agent cannot confirm its effective settings and prevent unmanaged delegation. Choose a verifiable client or reset the affected role.")
	}
	return runner, nil
}

func (k Kinds) Run(ctx context.Context, job Job, host Host) error {
	runner, err := k.of(job)
	if err != nil {
		return err
	}
	return runner.Run(ctx, job, host)
}

func (k Kinds) Told(ctx context.Context, job Job) (string, error) {
	runner, err := k.of(job)
	if err != nil {
		return "", err
	}
	return runner.Told(ctx, job)
}

func (k Kinds) Help(ctx context.Context, job Job, host Host, prompt string) (string, error) {
	runner, err := k.of(job)
	if err != nil {
		return "", err
	}
	helping, ok := runner.(Helping)
	if !ok {
		return "", &Failure{Reason: protocol.Other, Err: fmt.Errorf("%s can't help other agents", job.Kind.Name)}
	}
	return helping.Help(ctx, job, host, prompt)
}

// Place is where an agent runs.
type Place struct {
	System string // as in runtime.GOOS
	Boxed  bool
}

// Tried are the places in which agents that Outpost has no code for were tried on a real computer. In all others they stay off.
var Tried = map[Place]bool{{"linux", false}: true, {"linux", true}: true, {"darwin", false}: true}

// Keeps says why this agent can't be held to what the person chose, or nothing. Then it must not start. `by` is whose agent it is, when that isn't who runs
// this computer.
//
// What holds an agent that Outpost has no code for is the sandbox, with its gate for commands, and else only that it asks. Without the sandbox, nothing holds one
// that doesn't ask. README.md says what is left.
func Keeps(kind settings.Kind, s settings.Settings, sandbox protocol.Sandbox, by string) *Failure {
	if kind.Way == settings.WayOwn || kind.ID == "" {
		return nil
	}
	boxed := sandbox == protocol.SandboxOn
	if boxed && runtime.GOOS == "darwin" { // which only has the commands of an agent in it, and those only when the agent sees to it
		return &Failure{Reason: protocol.NoSandbox, Err: fmt.Errorf("the sandbox of a Mac only holds the commands of an agent and not %s itself", kind.Name)}
	}
	if !Tried[Place{runtime.GOOS, boxed}] {
		return &Failure{Reason: protocol.Other, Err: fmt.Errorf("%s doesn't work on this system yet", kind.Name)}
	}
	if by != "" && !boxed {
		return &Failure{Reason: protocol.NoSandbox, Err: fmt.Errorf("%s only works for others in the sandbox", kind.Name)}
	}
	unasked := known.Unasked(kind)
	for _, of := range []protocol.Asked{protocol.AskedEdit, protocol.AskedCommands, protocol.AskedCommit, protocol.AskedPullRequest, protocol.AskedPushMain, protocol.AskedDeploy} {
		is := s.Of(of)
		if is == protocol.Allow {
			continue
		}
		if kind.Can.Asks == protocol.Does {
			if of == protocol.AskedEdit || boxed || len(unasked) == 0 {
				continue
			}
			return &Failure{Reason: protocol.CantKeep, Permission: of, Err: fmt.Errorf("%s runs commands without a question because of %s, so it can't be held to %q, which is set to %q. Turn on the sandbox, or move that file away",
				kind.Name, strings.Join(unasked, ", "), of, is)}
		}
		if boxed {
			switch {
			case of == protocol.AskedEdit && is == protocol.Never: // the folder is only for reading
				continue
			case of == protocol.AskedCommands && is == protocol.Ask: // the gate
				continue
			case of != protocol.AskedEdit && of != protocol.AskedCommands: // the gate, and there is no login
				continue
			}
		}
		return &Failure{Reason: protocol.CantKeep, Permission: of, Err: fmt.Errorf("%s can't be held to %q, which is set to %q, because it isn't known to ask", kind.Name, of, is)}
	}
	return nil
}

func (k Kinds) Verify(ctx context.Context, job Job, host Host) error {
	runner, err := k.of(job)
	if err != nil {
		return err
	}
	v, ok := runner.(Verifier)
	if !ok {
		return PolicyUnsupported(job, "This provider cannot preflight a safe replacement")
	}
	return v.Verify(ctx, job, host)
}

// Discover routes to the locally configured agent without starting a chat.
func (k Kinds) Discover(ctx context.Context, job Job, host Host) (protocol.Inventory, error) {
	job.Policy = nil
	runner, err := k.of(job)
	if err != nil {
		return protocol.Inventory{}, err
	}
	d, ok := runner.(Discoverer)
	if !ok {
		return protocol.Inventory{Models: []protocol.ModelEntry{}, ModelReason: "This agent does not report model controls", EffortReason: "This agent does not report effort controls"}, nil
	}
	return d.Discover(ctx, job, host)
}
