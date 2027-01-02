package claude

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
)

// Verify checks the requested model and reasoning effort against Claude Code's
// discovered account-scoped catalog without sending a prompt.
func (r *Runner) Verify(ctx context.Context, job agents.Job, host agents.Host) error {
	provider := job.Kind.ID
	if provider == "" {
		provider = protocol.ClaudeCode
	}
	role := job.Role
	if role == "" {
		role = protocol.ChatRole
	}
	var choice protocol.RoleChoice
	if job.Policy != nil {
		if err := job.Policy.Check(); err != nil {
			return err
		}
		choice = job.Policy.Choice(provider, role)
	}
	var wantModel string
	if choice.Model != nil {
		if choice.Model.ID == "" && (choice.Model.Family != "" || choice.Model.Tier != "") {
			return errors.New("Claude Code requires a specific model ID")
		}
		wantModel = choice.Model.ID
	}
	wantEffort := choice.Effort
	if wantModel != "" || wantEffort != "" {
		check := protocol.RoleChoice{Effort: wantEffort}
		if wantModel != "" {
			check.Model = &protocol.ModelChoice{ID: wantModel}
		}
		if err := check.CheckOverride(); err != nil {
			return err
		}
	}
	inv, err := r.Discover(ctx, job, host)
	if err != nil {
		return err
	}
	var actualModel, actualEffort string
	if wantModel != "" {
		var matched *protocol.ModelEntry
		for i := range inv.Models {
			m := &inv.Models[i]
			if m.ID == wantModel || (m.Canonical != "" && m.Canonical == wantModel) {
				matched = m
				break
			}
		}
		if matched == nil {
			return fmt.Errorf("Model %q is not available in Claude Code", wantModel)
		}
		actualModel = wantModel
		if wantEffort != "" {
			if len(matched.Efforts) > 0 && !slices.Contains(matched.Efforts, wantEffort) {
				return fmt.Errorf("Claude Code model %q does not support reasoning effort %q", wantModel, wantEffort)
			}
			actualEffort = wantEffort
		} else {
			actualEffort = legacyChatEffort
			if len(matched.Efforts) > 0 && !slices.Contains(matched.Efforts, actualEffort) {
				actualEffort = matched.Efforts[0]
			}
		}
	} else {
		if len(inv.Models) > 0 {
			actualModel = inv.Models[0].ID
		}
		if wantEffort != "" {
			hasAdvertised := false
			supported := false
			for _, m := range inv.Models {
				if len(m.Efforts) > 0 {
					hasAdvertised = true
					if slices.Contains(m.Efforts, wantEffort) {
						supported = true
						actualModel = m.ID
						break
					}
				}
			}
			if hasAdvertised && !supported {
				return fmt.Errorf("Claude Code does not support reasoning effort %q", wantEffort)
			}
			actualEffort = wantEffort
		} else {
			actualEffort = legacyChatEffort
			if len(inv.Models) > 0 && len(inv.Models[0].Efforts) > 0 && !slices.Contains(inv.Models[0].Efforts, actualEffort) {
				actualEffort = inv.Models[0].Efforts[0]
			}
		}
	}
	if job.Report != nil {
		run, gen := "", int64(1)
		if job.NewRun != nil {
			run, gen = job.NewRun()
		}
		var rev int64
		if job.Policy != nil {
			rev = job.Policy.Revision
		}
		var modelIDs []string
		for _, m := range inv.Models {
			if len(modelIDs) >= 64 {
				break
			}
			modelIDs = append(modelIDs, m.ID)
		}
		job.Report(protocol.Runtime{
			Start:           job.Start,
			Run:             run,
			Generation:      gen,
			Provider:        provider,
			Role:            role,
			Revision:        rev,
			State:           "verified",
			RequestedModel:  wantModel,
			RequestedEffort: wantEffort,
			Model:           actualModel,
			Effort:          actualEffort,
			Request:         job.Request,
			Models:          modelIDs,
		})
	}
	return nil
}
