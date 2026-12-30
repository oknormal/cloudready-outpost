package codex

import (
	"context"
	"errors"
	"slices"

	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
)

// These capabilities can run an unconstrained descendant or change models during a turn.
var constrainedFeatures = []string{"multi_agent", "multi_agent_v2", "multi_agent_v2_dynamic_tools", "multi_agent_mode", "collab", "spawn_agent", "runtime_agent_instances", "step_model_switching", "reasoning_effort_override"}

type availableModel struct {
	Hidden  bool   `json:"hidden"`
	ID      string `json:"id"`
	Model   string `json:"model"`
	Efforts []struct {
		Effort string `json:"reasoningEffort"`
	} `json:"supportedReasoningEfforts"`
}

func (w *way) selectPolicy(ctx context.Context) error {
	if w.generation == 0 {
		w.generation = 1
	}
	role := w.Job.Role
	if role == "" {
		role = protocol.ChatRole
	}
	w.Job.Role = role
	choice := w.Job.Policy.Choice(w.Job.Kind.ID, role)
	if over := w.Job.Refine; over != nil {
		if over.Model != nil {
			choice.Model = over.Model
		}
		if over.Effort != "" {
			choice.Effort = over.Effort
		}
	}
	w.selection = &choice
	if err := w.Job.Policy.Check(); err != nil {
		return w.refused("failed", "Invalid personal policy", "", nil)
	}
	if choice.Model.ID != "" && w.Job.Policy.Blocked(choice.Model.ID) {
		return w.refused("unsupported", "The selected model is blocked by your personal preferences", "", nil)
	}
	all := []availableModel{}
	ask := map[string]any{"limit": 100, "includeHidden": true}
	complete := false
	for range 20 {
		var page struct {
			Data []availableModel `json:"data"`
			Next string           `json:"nextCursor"`
		}
		if err := w.Ask(ctx, "model/list", ask, &page); err != nil {
			return w.refused("unsupported", "Codex cannot verify available models and effort levels", "", nil)
		}
		all = append(all, page.Data...)
		if page.Next == "" {
			complete = true
			break
		}
		ask["cursor"] = page.Next
	}
	w.capture(all)
	if !complete {
		return w.refused("unsupported", "Codex model discovery was incomplete", "", nil)
	}
	for _, m := range all {
		if len(w.models) < 64 && w.suggestion(m, all) {
			w.models = append(w.models, m.Model)
		}
	}
	resolved, err := agents.Resolve(w.Job.Policy, w.Job.Kind.ID, role, catalogOf(all), w.Job.Refine)
	w.selection = &resolved
	if err != nil {
		return w.refused("unsupported", protocol.OneLine(err.Error(), 500), "", nil)
	}
	return nil
}
func (w *way) report(state, detail, model string, effort *string) bool {
	if w.Job.Report == nil {
		return true
	}
	m := protocol.Runtime{Start: w.Job.Start, Run: w.run, Provider: w.Job.Kind.ID, Role: w.Job.Role, Revision: 0, Generation: w.generation, State: state, Detail: detail, Model: model, Parent: w.Job.Parent, Request: w.Job.Request, Models: w.models}
	if w.Job.Policy != nil {
		m.Revision = w.Job.Policy.Revision
	}
	if effort != nil {
		if slices.Contains([]string{"low", "medium", "high", "xhigh"}, *effort) {
			m.Effort = *effort
		} else {
			m.Detail = protocol.OneLine(m.Detail+" Client reported unsupported effort: "+*effort, 500)
		}
	}
	if model != "" {
		if err := (protocol.RoleChoice{Model: &protocol.ModelChoice{ID: model}}).CheckOverride(); err != nil {
			m.Model = ""
			m.Detail = protocol.OneLine(m.Detail+" The client returned an invalid model identifier", 500)
		}
	}
	if w.selection != nil {
		m.RequestedModel = w.selection.Model.ID
		m.RequestedEffort = w.selection.Effort
	}
	if m.State == "verified" && (m.Model == "" || m.Effort == "") {
		m.State = "unsupported"
		m.Detail = protocol.OneLine("The client did not report valid model and effort. "+m.Detail, 500)
		w.Job.Run = ""
	}
	w.Job.Report(m)
	return m.State == "verified"
}
func (w *way) refused(state, detail, model string, effort *string) error {
	w.report(state, detail, model, effort)
	return &agents.Failure{Reason: protocol.Other, Err: errors.New(detail)}
}

func (w *way) discover(ctx context.Context) {
	var page struct {
		Data []availableModel `json:"data"`
	}
	if w.Ask(ctx, "model/list", map[string]any{"limit": 64, "includeHidden": false}, &page) != nil {
		return
	}
	w.capture(page.Data)
	for _, m := range page.Data {
		if len(w.models) < 64 && w.suggestion(m, page.Data) {
			w.models = append(w.models, m.Model)
		}
	}
}

func (w *way) capture(all []availableModel) {
	if w.Job.Models == nil {
		return
	}
	catalog := catalogOf(all)
	w.Job.Models(catalog)
}
func catalogOf(all []availableModel) []agents.ModelInfo {
	catalog := []agents.ModelInfo{}
	for _, m := range all {
		entry := agents.ModelInfo{ID: m.ID, Canonical: m.Model}
		for _, e := range m.Efforts {
			entry.Efforts = append(entry.Efforts, e.Effort)
		}
		catalog = append(catalog, entry)
	}
	return catalog
}

// VerifyCurrent reads provider-confirmed thread state again before every prompt.
func (w *way) VerifyCurrent(ctx context.Context) error {
	w.mu.Lock()
	violation := w.violation
	w.mu.Unlock()
	if violation != nil {
		return violation
	}
	if w.Job.Policy == nil {
		return nil
	}
	var is struct {
		Thread struct {
			Model  string  `json:"model"`
			Effort *string `json:"reasoningEffort"`
		} `json:"thread"`
	}
	if w.Ask(ctx, "thread/read", map[string]any{"threadId": w.Before(), "includeTurns": false}, &is) != nil {
		return w.refused("unsupported", "Codex could not verify the current model and reasoning effort before work", "", nil)
	}
	if is.Thread.Model == "" || is.Thread.Effort == nil {
		return w.refused("unsupported", "Codex did not report both model and reasoning effort; work is on hold", is.Thread.Model, is.Thread.Effort)
	}
	if is.Thread.Model != w.selection.Model.ID || *is.Thread.Effort != w.selection.Effort {
		return w.refused("mismatched", "The current thread reported a different model or effort; work is on hold", is.Thread.Model, is.Thread.Effort)
	}
	features, err := w.features(ctx, w.Before())
	if err != nil {
		return w.refused("unsupported", "Codex could not verify native delegation is disabled", is.Thread.Model, is.Thread.Effort)
	}
	for _, f := range features {
		if f.Enabled && (slices.Contains(constrainedFeatures, f.Name) || slices.Contains(off, f.Name)) {
			return w.refused("unsupported", "Codex enabled native delegation or another constrained feature; work is on hold", is.Thread.Model, is.Thread.Effort)
		}
	}
	return nil
}

func (w *way) suggestion(m availableModel, all []availableModel) bool {
	if m.Hidden || m.ID != m.Model || (protocol.RoleChoice{Model: &protocol.ModelChoice{ID: m.ID}}).CheckOverride() != nil {
		return false
	}
	supported := false
	for _, e := range m.Efforts {
		if slices.Contains([]string{"low", "medium", "high", "xhigh"}, e.Effort) {
			supported = true
		}
	}
	return supported && !agents.BlockedModel(w.Job.Policy, catalogOf([]availableModel{m})[0], catalogOf(all))
}
