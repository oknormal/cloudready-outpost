// Package acp runs any agent that speaks the Agent Client Protocol, which is JSON-RPC over the input and output of the program that who runs this computer
// added. Nothing in here is about one of them.
//
//	acp.go      starts it, once more after a crash, and stops it
//	session.go  gives it one message after another, and ends its turn when the person has something to read now
//	permits.go  answers what it asks permission for
//	way.go      what is only about this protocol, and what another way of talking to an agent has to do. See internal/codex
//	talk.go     the lines
//	each.go     is for one that is started for each message. See internal/replies
//
// It doesn't connect to CloudReady: Outpost holds its chat, see the package chat, and it gets the tools over the package bridge.
package acp

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/chat"
	"github.com/oknormal/cloudready-outpost/internal/keep"
	"github.com/oknormal/cloudready-outpost/internal/known"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

// Runner is an agents.Runner. main has to call bridge.Hook first, and those that claude.Runner needs.
type Runner struct {
	*keep.Keeper
	Version string // of Outpost
	// Env is for tests: further variables for the agent.
	Env []string
	// Begins is how long the agent has to begin.
	Begins time.Duration
	// Patience is how long the agent has to end a turn after that was stopped.
	Patience time.Duration
	// Again is how often a usage limit is tried.
	Again time.Duration
	// Speaks is another way to talk to an agent. Without it, that is the Agent Client Protocol.
	Speaks func(*Session) Way
	// Each says that nothing of the agent lives between two turns: its Way starts the program for each of them, with Session.Once.
	Each bool
}

// Look says whether an agent can start, as far as that is known without starting it.
func Look(kind settings.Kind) error {
	if len(kind.Command) == 0 {
		return &agents.Failure{Reason: protocol.NotInstalled, Err: fmt.Errorf("%s has no command", kind.Name)}
	}
	info, err := os.Stat(kind.Command[0])
	if err == nil && info.IsDir() {
		err = fmt.Errorf("%s is a folder", kind.Command[0])
	}
	if err != nil {
		return &agents.Failure{Reason: protocol.NotInstalled, Err: fmt.Errorf("the program of %s isn't there: %w", kind.Name, err)}
	}
	return nil
}

func (r *Runner) Run(ctx context.Context, job agents.Job, host agents.Host) (err error) {
	defer r.Uses()()
	if job.PolicyRequired() && job.Kind.Way != settings.WayCodex {
		return agents.PolicyUnsupported(job, "This provider cannot verify personal model preferences")
	}
	if err := Look(job.Kind); err != nil {
		return err
	}
	files, err := logins(job)
	if err != nil {
		return err
	}
	place, err := r.NewPlace(ctx, job, host)
	if err != nil {
		return err
	}
	defer place.End()
	its := &talks{chat: chat.New(host, job.Address, r.Version), session: job.Resume, changed: job.Resume != ""}
	for again := false; ; {
		if err := job.CheckLegacy(ctx); err != nil {
			return err
		}
		s := &Session{Agent: place.Agent(""), place: place, talks: its, runner: r, files: files, open: map[int]context.CancelFunc{}, uses: map[string]Use{}, allowed: map[string]bool{}}
		s.Agent.HelperStarting = func() {
			if usage := s.TurnUsage(); usage != nil {
				usage.Invalidate()
			}
		}
		err := s.run(ctx, place.Work)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		var failure *agents.Failure
		if errors.As(err, &failure) {
			return err
		}
		if errors.Is(err, errStuck) { // what it was at is over, so there is nothing to continue
			host.Log("%s went on after it was stopped, so it was ended, and is started again", job.Kind.Name)
			its.turn, its.left = nil, nil
			continue
		}
		if again {
			return &agents.Failure{Reason: protocol.Crashed, Err: err}
		}
		host.Log("%s ended by itself, so it is started once more: %v", job.Kind.Name, err)
		its.crashed, again = true, true
	}
}

// Help is one session with one message. A helper that crashes isn't started once more: the agent that asked hears it, and knows what to do.
func (r *Runner) Help(ctx context.Context, job agents.Job, host agents.Host, prompt string) (string, error) {
	if err := job.CheckLegacy(ctx); err != nil {
		return "", err
	}
	if job.PolicyRequired() && job.Kind.Way != settings.WayCodex {
		return "", agents.PolicyUnsupported(job, "This provider cannot verify personal model preferences")
	}
	defer r.Uses()()
	if err := Look(job.Kind); err != nil {
		return "", err
	}
	files, err := logins(job)
	if err != nil {
		return "", err
	}
	place, err := r.NewPlace(ctx, job, host)
	if err != nil {
		return "", err
	}
	defer place.End()
	s := &Session{Agent: place.Agent(""), place: place, talks: &talks{}, runner: r, files: files, open: map[int]context.CancelFunc{}, uses: map[string]Use{}, allowed: map[string]bool{}}
	s.lives = func(ctx context.Context) error {
		if err := s.begin(ctx); err != nil {
			return err
		}
		for next := []chat.Block{chat.Text(keep.Asked(s.Job, prompt))}; len(next) > 0; next = s.waits() { // it goes on when it ended because of a refusal
			if err := s.take(ctx, next); err != nil {
				return err
			}
		}
		if s.answer == "" {
			return &agents.Said{Text: "It ended its turn and said nothing."}
		}
		return nil
	}
	if err := s.run(ctx, place.Work); err != nil {
		return "", err
	}
	return s.answer, nil
}

// logins gives what the agent needs from the home folder, as paths in there. In the sandbox it would only look as if nobody was logged in when one is missing.
func logins(job agents.Job) (files []string, err error) {
	if job.Sandbox != protocol.SandboxOn {
		return nil, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	needs, _ := known.Files(job.Kind)
	for _, rel := range needs {
		path := filepath.Join(home, rel)
		if !filepath.IsLocal(rel) || rel == "." {
			return nil, &agents.Failure{Reason: protocol.Other, Err: fmt.Errorf("the login of %s in %s isn't in the home folder", job.Kind.Name, path)}
		}
		info, err := os.Lstat(path)
		if errors.Is(err, fs.ErrNotExist) && len(job.Kind.Login) == 0 { // a known one makes these itself, and can do without a login
			if err = os.MkdirAll(path, 0o700); err == nil {
				info, err = os.Lstat(path)
			}
		}
		if errors.Is(err, fs.ErrNotExist) {
			return nil, &agents.Failure{Reason: protocol.NotLoggedIn, Err: fmt.Errorf("%s isn't there. %s", path, known.HowToLogIn(job.Kind))}
		}
		if err != nil {
			return nil, err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return nil, &agents.Failure{Reason: protocol.Other, Err: fmt.Errorf("%s is a link now, which isn't opened in the sandbox. Add %s again with the folder that it leads to", path, job.Kind.Name)}
		}
		files = append(files, rel)
	}
	return files, nil
}
