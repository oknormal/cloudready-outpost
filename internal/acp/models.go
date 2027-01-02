package acp

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/chat"
	"github.com/oknormal/cloudready-outpost/internal/keep"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
)

type sessionModels struct {
	Current   string `json:"currentModelId"`
	Available []struct {
		ID   string `json:"modelId"`
		Name string `json:"name"`
	} `json:"availableModels"`
}

type sessionResponse struct {
	ID      string            `json:"sessionId"`
	Options []discoveryOption `json:"configOptions"`
	Models  sessionModels     `json:"models"`
}

func extractSessionConfig(options []discoveryOption, models sessionModels) (modelOptID, model, effortOptID, effort string) {
	for _, option := range options {
		cat := strings.ToLower(option.Category)
		id := strings.ToLower(option.ID)
		switch {
		case cat == "model" || (modelOptID == "" && id == "model"):
			modelOptID = cmp.Or(option.ID, "model")
			if option.Current != "" {
				model = option.Current
			}
		case cat == "thought_level" || (effortOptID == "" && (id == "thought_level" || id == "reasoning_effort" || id == "effort")):
			effortOptID = cmp.Or(option.ID, "thought_level")
			if option.Current != "" {
				effort = option.Current
			}
		}
	}
	if model == "" {
		model = models.Current
	}
	return modelOptID, model, effortOptID, effort
}

func optionHasValue(options []discoveryOption, targetID, want string) bool {
	var has func([]discoveryItem) bool
	has = func(items []discoveryItem) bool {
		for _, item := range items {
			if len(item.Options) != 0 {
				if has(item.Options) {
					return true
				}
			} else if item.Value == want {
				return true
			}
		}
		return false
	}
	for _, option := range options {
		if option.ID == targetID || (option.ID == "" && strings.EqualFold(option.Category, targetID)) {
			return has(option.Options)
		}
	}
	return false
}

// configureSession applies optional chat startup preferences and records observed
// runtime metadata. Missing controls or provider rejections fall back cleanly,
// while transport crashes, auth failures, and cancellations propagate.
func (s protocolOf) configureSession(ctx context.Context, options []discoveryOption, models sessionModels) error {
	modelOptID, observedModel, effortOptID, observedEffort := extractSessionConfig(options, models)
	role := s.Job.Role
	if role == "" {
		role = protocol.ChatRole
	}
	isChat := s.Job.Helps == "" && role == protocol.ChatRole
	var wantModel, wantEffort string
	var wantTierOrFamily bool
	sessionID := s.Before()
	configErr := func(err error) error {
		if ctx.Err() != nil {
			return context.Cause(ctx)
		}
		var no *Wrong
		if !errors.As(err, &no) || no.Code == NeedsLogin {
			return err
		}
		return nil
	}
	if (isChat || s.Job.Preflight) && s.Job.Policy != nil {
		choice := s.Job.Policy.Choice(s.Job.Kind.ID, role)
		if choice.Model != nil {
			wantModel = choice.Model.ID
			wantTierOrFamily = wantModel == "" && (choice.Model.Family != "" || choice.Model.Tier != "")
		}
		wantEffort = choice.Effort
	}
	if wantModel != "" && wantModel != observedModel {
		switch {
		case modelOptID != "":
			var updated struct {
				Options []discoveryOption `json:"configOptions"`
			}
			if err := s.Ask(ctx, "session/set_config_option", map[string]any{"sessionId": sessionID, "configId": modelOptID, "value": wantModel}, &updated); err != nil {
				if fatal := configErr(err); fatal != nil {
					return fatal
				}
				s.Host.Log("%s could not set startup model %q (%v); continuing with default", s.Job.Kind.Name, wantModel, err)
			} else if len(updated.Options) > 0 {
				options = updated.Options
				_, observedModel, effortOptID, observedEffort = extractSessionConfig(options, models)
			} else {
				observedModel = wantModel
				models.Current = wantModel
			}
		case len(models.Available) > 0 || models.Current != "":
			if err := s.Ask(ctx, "session/set_model", map[string]any{"sessionId": sessionID, "modelId": wantModel}, nil); err != nil {
				if fatal := configErr(err); fatal != nil {
					return fatal
				}
				s.Host.Log("%s could not set startup model %q (%v); continuing with default", s.Job.Kind.Name, wantModel, err)
			} else {
				observedModel = wantModel
				models.Current = wantModel
			}
		default:
			s.Host.Log("%s does not expose a startup model control; continuing with default", s.Job.Kind.Name)
		}
	}
	targetEffort := wantEffort
	defaultEffort := false
	if targetEffort == "" && isChat && !s.Job.Preflight && effortOptID != "" && optionHasValue(options, effortOptID, "medium") {
		targetEffort = "medium"
		defaultEffort = true
	}
	if targetEffort != "" && targetEffort != observedEffort {
		if effortOptID != "" {
			var updated struct {
				Options []discoveryOption `json:"configOptions"`
			}
			if err := s.Ask(ctx, "session/set_config_option", map[string]any{"sessionId": sessionID, "configId": effortOptID, "value": targetEffort}, &updated); err != nil {
				if fatal := configErr(err); fatal != nil {
					return fatal
				}
				if !defaultEffort {
					s.Host.Log("%s could not set startup reasoning effort %q (%v); continuing with default", s.Job.Kind.Name, targetEffort, err)
				}
			} else if len(updated.Options) > 0 {
				options = updated.Options
				_, observedModel, _, observedEffort = extractSessionConfig(options, models)
			} else {
				observedEffort = targetEffort
			}
		} else if !defaultEffort {
			s.Host.Log("%s does not expose a startup reasoning effort control; continuing with default", s.Job.Kind.Name)
		}
	}
	if observedModel != "" || observedEffort != "" {
		s.RunsWith(chat.Runtime{Model: observedModel, Effort: observedEffort})
	}
	inv := acpInventory(options, models)
	if s.Job.Models != nil && len(inv.Models) > 0 {
		catalog := make([]agents.ModelInfo, 0, len(inv.Models))
		for _, m := range inv.Models {
			catalog = append(catalog, agents.ModelInfo{ID: m.ID, Canonical: m.ID, Efforts: m.Efforts})
		}
		s.Job.Models(catalog)
	}
	modelSatisfied := !wantTierOrFamily && (wantModel == "" || observedModel == wantModel)
	effortSatisfied := wantEffort == "" || observedEffort == wantEffort
	if s.Job.Preflight && (!modelSatisfied || !effortSatisfied) {
		return errors.New("The agent did not accept the requested chat startup setting")
	}
	if s.Job.Report != nil && modelSatisfied && effortSatisfied && (observedModel != "" || observedEffort != "") {
		checkChoice := protocol.RoleChoice{Effort: observedEffort}
		if observedModel != "" {
			checkChoice.Model = &protocol.ModelChoice{ID: observedModel}
		}
		if checkChoice.CheckOverride() == nil {
			run, gen := s.CurrentRun(), int64(1)
			if s.Job.NewRun != nil {
				run, gen = s.Job.NewRun()
			}
			if gen < 1 {
				gen = 1
			}
			if run != "" {
				s.SetRun(run)
				var rev int64
				if s.Job.Policy != nil {
					rev = s.Job.Policy.Revision
				}
				var modelIDs []string
				for _, m := range inv.Models {
					if len(modelIDs) >= 64 {
						break
					}
					modelIDs = append(modelIDs, m.ID)
				}
				s.Job.Report(protocol.Runtime{
					Start:           s.Job.Start,
					Run:             run,
					Provider:        s.Job.Kind.ID,
					Role:            role,
					Revision:        rev,
					Generation:      gen,
					Model:           observedModel,
					Effort:          observedEffort,
					RequestedModel:  wantModel,
					RequestedEffort: wantEffort,
					State:           "verified",
					Request:         s.Job.Request,
					Models:          modelIDs,
				})
			}
		}
	}
	return nil
}

// Discover reads ACP's initial configuration without sending a prompt.
func (s protocolOf) Discover(ctx context.Context) (protocol.Inventory, error) {
	var init can
	if err := s.Ask(ctx, "initialize", map[string]any{"protocolVersion": speaks, "clientInfo": map[string]any{"name": keep.Own, "title": "Outpost", "version": s.runner.Version}, "clientCapabilities": map[string]any{"fs": map[string]any{"readTextFile": false, "writeTextFile": false}, "terminal": false}}, &init); err != nil {
		if ctx.Err() != nil {
			return protocol.Inventory{}, context.Cause(ctx)
		}
		if why := s.why(err); why != err {
			return protocol.Inventory{}, why
		}
		return protocol.Inventory{}, errors.New("The agent could not initialize discovery")
	}
	if init.Version != speaks {
		return protocol.Inventory{}, errors.New("The agent speaks an unsupported ACP version")
	}
	var made sessionResponse
	if err := s.Ask(ctx, "session/new", map[string]any{"cwd": s.Project.Now(), "mcpServers": []any{}}, &made); err != nil || made.ID == "" {
		if ctx.Err() != nil {
			return protocol.Inventory{}, context.Cause(ctx)
		}
		if err != nil {
			if why := s.why(err); why != err {
				return protocol.Inventory{}, why
			}
		}
		return protocol.Inventory{}, errors.New("The agent could not open a discovery session")
	}
	return acpInventory(made.Options, made.Models), nil
}

type discoveryItem struct {
	Value   string          `json:"value"`
	Name    string          `json:"name"`
	Options []discoveryItem `json:"options"`
}
type discoveryOption struct {
	ID       string          `json:"id"`
	Category string          `json:"category"`
	Current  string          `json:"currentValue"`
	Options  []discoveryItem `json:"options"`
}

func acpInventory(options []discoveryOption, models sessionModels) protocol.Inventory {
	result := protocol.Inventory{Models: []protocol.ModelEntry{}}
	seenModels := map[string]bool{}
	seenEfforts := map[string]bool{}
	var efforts []string
	var visit func([]discoveryItem, func(discoveryItem))
	visit = func(items []discoveryItem, add func(discoveryItem)) {
		for _, item := range items {
			if len(item.Options) != 0 {
				visit(item.Options, add)
			} else if item.Value != "" {
				add(item)
			}
		}
	}
	addModel := func(id, name string) {
		if id == "" || seenModels[id] || len(result.Models) >= 512 {
			return
		}
		if (protocol.RoleChoice{Model: &protocol.ModelChoice{ID: id}}).CheckOverride() != nil {
			return
		}
		seenModels[id] = true
		result.Models = append(result.Models, protocol.ModelEntry{ID: id, Name: protocol.OneLine(name, 128)})
	}
	for _, option := range options {
		cat := strings.ToLower(option.Category)
		id := strings.ToLower(option.ID)
		switch {
		case cat == "model" || id == "model":
			visit(option.Options, func(item discoveryItem) {
				addModel(item.Value, item.Name)
			})
		case cat == "thought_level" || id == "thought_level" || id == "reasoning_effort" || id == "effort":
			visit(option.Options, func(item discoveryItem) {
				if seenEfforts[item.Value] || len(efforts) >= 32 {
					return
				}
				if (protocol.RoleChoice{Effort: item.Value}).CheckOverride() != nil {
					return
				}
				seenEfforts[item.Value] = true
				efforts = append(efforts, item.Value)
			})
		}
	}
	if len(result.Models) == 0 {
		for _, m := range models.Available {
			addModel(m.ID, m.Name)
		}
	}
	if len(efforts) > 0 {
		for i := range result.Models {
			result.Models[i].Efforts = slices.Clone(efforts)
		}
	}
	if len(result.Models) == 0 {
		result.ModelReason = "This agent did not report selectable models"
	}
	if len(efforts) == 0 {
		result.EffortReason = "This agent did not report reasoning effort options"
	}
	return result
}
