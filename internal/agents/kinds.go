package agents

import (
	"context"
	"fmt"
	"runtime"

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
		runner = k.Own[protocol.ClaudeCode]
	} else if job.Kind.Way == settings.WayOwn {
		runner = k.Own[job.Kind.ID]
	}
	if runner == nil {
		return nil, &Failure{Reason: protocol.Other, Err: fmt.Errorf("this Outpost can't run %s, which has the way %q", job.Kind.Name, job.Kind.Way)}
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

// Keeps says why this agent can't be held to what the person chose, or nothing. Then it must not start. `by` is whose agent it is, when that isn't who runs
// this computer.
func Keeps(kind settings.Kind, s settings.Settings, sandbox protocol.Sandbox, by string) *Failure {
	if kind.Way == settings.WayOwn || kind.ID == "" {
		return nil
	}
	if by != "" {
		return &Failure{Reason: protocol.NoAgent, Err: fmt.Errorf("%s only works for who runs this computer yet", kind.Name)}
	}
	if runtime.GOOS != "linux" {
		if sandbox == protocol.SandboxOn {
			return &Failure{Reason: protocol.NoSandbox, Err: fmt.Errorf("the sandbox of this system can't hold %s", kind.Name)}
		}
		return &Failure{Reason: protocol.Other, Err: fmt.Errorf("%s only works on Linux yet", kind.Name)}
	}
	for _, of := range []protocol.Asked{protocol.AskedEdit, protocol.AskedCommands, protocol.AskedCommit, protocol.AskedPullRequest, protocol.AskedPushMain, protocol.AskedDeploy} {
		if is := s.Of(of); is != protocol.Allow {
			return &Failure{Reason: protocol.CantKeep, Permission: of, Err: fmt.Errorf("%s can't be held to %q, which is set to %q", kind.Name, of, is)}
		}
	}
	return nil
}
