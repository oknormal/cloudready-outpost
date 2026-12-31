package acp

import (
	"context"
	"errors"

	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

// Verify uses the same launcher and client checks as Run, but never sends a turn.
// The ephemeral provider session and local files are removed before returning.
func (r *Runner) Verify(ctx context.Context, job agents.Job, host agents.Host) error {
	if job.PolicyRequired() && job.Kind.Way != settings.WayCodex {
		return agents.PolicyUnsupported(job, "This provider cannot preflight a personal model policy")
	}
	defer r.Uses()()
	if err := Look(job.Kind); err != nil {
		return err
	}
	job.Preflight = true
	resume := job.Resume
	job.Resume = ""
	job.Tools = nil
	job.DelegateTools = nil
	files, err := logins(job)
	if err != nil {
		return err
	}
	place, err := r.NewPlace(ctx, job, host)
	if err != nil {
		return err
	}
	defer place.End()
	s := &Session{Agent: place.Agent(""), place: place, talks: &talks{}, runner: r, files: files, open: map[int]context.CancelFunc{}, uses: map[string]Use{}, allowed: map[string]bool{}}
	s.lives = func(ctx context.Context) error {
		if err := s.begin(ctx); err != nil {
			return err
		}
		// A new thread alone does not establish that this provider account
		// can see the old session. Probe it from this separate process while
		// the original is still alive, without writing to either thread.
		if resume != "" {
			var read struct {
				Thread struct {
					ID string `json:"id"`
				} `json:"thread"`
			}
			if err := s.Ask(ctx, "thread/read", map[string]any{"threadId": resume, "includeTurns": false}, &read); err != nil || read.Thread.ID != resume {
				return errors.New("the provider cannot recover this session")
			}
		}
		if v, ok := s.way.(interface{ VerifyCurrent(context.Context) error }); ok {
			return v.VerifyCurrent(ctx)
		}
		return nil
	}
	return s.run(ctx, place.Work)
}

// Discover starts the normal isolated client without tools or a work prompt.
func (r *Runner) Discover(ctx context.Context, job agents.Job, host agents.Host) (inventory protocol.Inventory, err error) {
	if r.Each {
		return protocol.Inventory{Models: []protocol.ModelEntry{}, ModelReason: "This agent does not report verified model controls", EffortReason: "This agent does not report verified effort controls"}, nil
	}
	defer r.Uses()()
	if err = Look(job.Kind); err != nil {
		return
	}
	job.Preflight, job.Discovery, job.Resume = true, true, ""
	job.Tools, job.DelegateTools, job.Policy = nil, nil, nil
	var files []string
	files, err = logins(job)
	if err != nil {
		return
	}
	place, err := r.NewPlace(ctx, job, host)
	if err != nil {
		return inventory, err
	}
	defer place.End()
	s := &Session{Agent: place.Agent(""), place: place, talks: &talks{}, runner: r, files: files, open: map[int]context.CancelFunc{}, uses: map[string]Use{}, allowed: map[string]bool{}}
	s.lives = func(ctx context.Context) error {
		d, ok := s.way.(interface {
			Discover(context.Context) (protocol.Inventory, error)
		})
		if !ok {
			inventory = protocol.Inventory{Models: []protocol.ModelEntry{}, ModelReason: "This agent does not report verified model controls", EffortReason: "This agent does not report verified effort controls"}
			return nil
		}
		inventory, err = d.Discover(ctx)
		return err
	}
	err = s.run(ctx, place.Work)
	return inventory, err
}
