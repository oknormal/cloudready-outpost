package acp

import (
	"cmp"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/bridge"
	"github.com/oknormal/cloudready-outpost/internal/chat"
	"github.com/oknormal/cloudready-outpost/internal/keep"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
)

// Way is how an agent is talked to while it lives: all that differs between the Agent Client Protocol, which is the one in here, and what another program speaks
// over its input and output, such as in internal/codex. Everything else is the same for all of them.
type Way interface {
	// Begin has it open a session, the one from before when it can, and says which one with Opened.
	Begin(ctx context.Context) error
	// Prompt gives it a message, and comes back when that turn is over. A *Wrong says what went wrong in it. Why it ended is for the log, but for "cancelled".
	Prompt(ctx context.Context, blocks []chat.Block) (why string, err error)
	// Cancel ends the turn that runs. Prompt comes back then.
	Cancel(ctx context.Context)
	// Got is about each request and each notification, one after the other. What takes longer goes to `working`.
	Got(ctx context.Context, l Line, working *sync.WaitGroup)
}

// Steers is a Way that can give a message to the turn that runs. It is an error when that didn't get it.
type Steers interface {
	Steer(ctx context.Context, blocks []chat.Block) error
}

// NativeTurns marks a Way that calls Session.TurnStarted when its runtime accepts the prompt.
type NativeTurns interface {
	NativeTurns()
}

// Limits is a Way that knows when a usage limit is over. It says whether that is so for this login.
type Limits interface {
	Limits(ctx context.Context) bool
}

// Hears is a Way that takes something else of what was heard than what CloudReady says to agents that have its tools. Nothing means that there is nothing to do.
type Hears interface {
	Hears(chat.Heard) []chat.Block
}

func (r *Runner) way(s *Session) Way {
	if r.Speaks != nil {
		return r.Speaks(s)
	}
	return protocolOf{s}
}

// begin is that of the way, in time.
func (s *Session) begin(ctx context.Context) error {
	ctx, over := context.WithTimeoutCause(ctx, cmp.Or(s.runner.Begins, begins), errors.New("it didn't begin"))
	defer over()
	return s.why(s.way.Begin(ctx))
}

// What a Way does with its session.

// Ask sends a request and waits for the answer. That can be a *Wrong.
func (s *Session) Ask(ctx context.Context, method string, params, result any) error {
	return s.talk.ask(ctx, method, params, result)
}

// Tell sends a notification.
func (s *Session) Tell(method string, params any) error { return s.talk.tell(method, params) }

// Answer answers a request.
func (s *Session) Answer(l Line, result any) error { return s.talk.answer(l.ID, result, nil) }

// Unknown answers a request that isn't known, and nothing else.
func (s *Session) Unknown(l Line) {
	if len(l.ID) > 0 {
		s.talk.answer(l.ID, nil, &Wrong{Code: unknownMethod, Message: "not known"})
	}
}

// Before is the session to go on with, or empty.
func (s *Session) Before() string {
	s.reading.Lock()
	defer s.reading.Unlock()
	return s.session
}

// Refreshing means there is a pending delivery for this specific session.
func (s *Session) Refreshing() bool { return s.refresh != nil }

// Opened says which session it has. A new one heard nothing yet.
func (s *Session) Opened(id string, fresh bool) {
	s.reading.Lock()
	defer s.reading.Unlock()
	s.session, s.fresh = id, fresh
}

// SetRun records the active run id for tool calls without racing with bridge readers.
func (s *Session) SetRun(run string) {
	s.reading.Lock()
	defer s.reading.Unlock()
	s.runID = run
}

// CurrentRun returns the active run id for CloudReady tool calls.
func (s *Session) CurrentRun() string {
	s.reading.Lock()
	defer s.reading.Unlock()
	if s.runID != "" {
		return s.runID
	}
	if s.Agent != nil {
		return s.Job.Run
	}
	return ""
}

// RunsWith records what the client reported for the session it just opened.
func (s *Session) RunsWith(runtime chat.Runtime) {
	s.reading.Lock()
	defer s.reading.Unlock()
	if runtime.Model == "" && runtime.Effort == "" {
		s.runtime = nil
		return
	}
	copy := runtime
	s.runtime = &copy
}

func (s *Session) currentRuntime() *chat.Runtime {
	s.reading.Lock()
	defer s.reading.Unlock()
	if s.runtime == nil {
		return nil
	}
	copy := *s.runtime
	return &copy
}

// Is says which version it is, and whether it takes pictures.
func (s *Session) Is(version string, pictures bool) { s.version, s.pictures = version, pictures }

// Instructions are all of them, for a way that has a place for that. The first message doesn't have them then.
func (s *Session) Instructions() string {
	s.knows = true
	return s.instructions(true)
}

// Wrote is what the agent wrote last in its turn. It is said in the chat when the agent didn't say anything there itself.
func (s *Session) Wrote(text string) {
	s.reading.Lock()
	defer s.reading.Unlock()
	if s.text.Len() < 1<<20 {
		s.text.WriteString(text)
	}
}

// Server is one that the agent gets its tools from.
type Server struct {
	Name, Command string
	Args          []string
}

// Servers are the two that it gets its tools from.
func (s *Session) Servers() (list []Server, err error) {
	self, err := s.Itself()
	if err != nil {
		return nil, err
	}
	for _, name := range []string{"cloudready", keep.Own} {
		if s.sockets[name] != "" {
			list = append(list, Server{name, self, bridge.Arguments(s.sockets[name])})
		}
	}
	return list, nil
}

// speaks is the version of the Agent Client Protocol.
const speaks = 1

// protocolOf is that one.
type protocolOf struct{ *Session }

func (s protocolOf) Prompt(ctx context.Context, blocks []chat.Block) (string, error) {
	var end struct {
		Why string `json:"stopReason"`
	}
	prompt := []jsontext.Value{}
	for _, b := range blocks {
		prompt = append(prompt, b.Raw)
	}
	err := s.Ask(ctx, "session/prompt", map[string]any{"sessionId": s.Before(), "prompt": prompt}, &end)
	return end.Why, err
}

func (s protocolOf) Cancel(context.Context) {
	s.Tell("session/cancel", map[string]any{"sessionId": s.Before()})
}

// servers have variables, because the protocol wants a list of them.
func (s protocolOf) servers() (list []any, err error) {
	all, err := s.Servers()
	for _, one := range all {
		list = append(list, map[string]any{"name": one.Name, "command": one.Command, "args": one.Args, "env": []any{}})
	}
	return list, err
}

// can is what the agent says about itself when it begins.
type can struct {
	Version int `json:"protocolVersion"`
	Agent   struct {
		Version string `json:"version"`
	} `json:"agentInfo"`
	Can struct {
		Load    bool `json:"loadSession"`
		Prompts struct {
			Image bool `json:"image"`
		} `json:"promptCapabilities"`
		Sessions struct {
			Resume jsontext.Value `json:"resume"`
		} `json:"sessionCapabilities"`
	} `json:"agentCapabilities"`
}

// Begin has it open a session, the one from before when it can.
func (s protocolOf) Begin(ctx context.Context) error {
	var is can
	if err := s.talk.ask(ctx, "initialize", map[string]any{"protocolVersion": speaks, "clientInfo": map[string]any{"name": keep.Own, "title": "Outpost", "version": s.runner.Version},
		"clientCapabilities": map[string]any{"fs": map[string]any{"readTextFile": false, "writeTextFile": false}, "terminal": false}}, &is); err != nil {
		return err
	}
	if is.Version != speaks {
		return &agents.Failure{Reason: protocol.Other, Err: fmt.Errorf("%s speaks version %d of the Agent Client Protocol, and Outpost version %d", s.Job.Kind.Name, is.Version, speaks)}
	}
	s.resumable = is.Can.Load || (len(is.Can.Sessions.Resume) > 0 && !slices.Contains([]string{"null", "false"}, string(is.Can.Sessions.Resume)))
	s.pictures, s.version = is.Can.Prompts.Image, is.Agent.Version
	servers, err := s.servers()
	if err != nil {
		return err
	}
	session := map[string]any{"cwd": s.Project.Now(), "mcpServers": servers}
	if before := s.Before(); before != "" {
		how := ""
		if len(is.Can.Sessions.Resume) > 0 && !slices.Contains([]string{"null", "false"}, string(is.Can.Sessions.Resume)) {
			how = "session/resume"
		} else if is.Can.Load { // it tells all that was said again, which nobody needs
			how = "session/load"
		}
		if how != "" {
			session["sessionId"] = before
			var resumed sessionResponse
			err := s.talk.ask(ctx, how, session, &resumed)
			if err == nil {
				return s.configureSession(ctx, resumed.Options, resumed.Models)
			}
			var no *Wrong
			if s.Refreshing() || !errors.As(err, &no) || no.Code == NeedsLogin {
				return err
			}
			s.Host.Log("%s can't go on with its session, so it starts anew: %v", s.Job.Kind.Name, err)
			delete(session, "sessionId")
		}
	}
	if s.Refreshing() {
		return errors.New("cannot resume the session after a tool update")
	}
	var made sessionResponse
	if err := s.talk.ask(ctx, "session/new", session, &made); err != nil {
		return err
	}
	if made.ID == "" {
		return errors.New("it opened no session")
	}
	s.Opened(made.ID, true)
	return s.configureSession(ctx, made.Options, made.Models)
}

// Got is each request and each notification of the agent.
func (s protocolOf) Got(ctx context.Context, l Line, working *sync.WaitGroup) {
	switch l.Method {
	case "session/update":
		s.updated(l.Params)
	case "session/request_permission":
		s.permission(ctx, l, working)
	default:
		if len(l.ID) > 0 {
			s.talk.answer(l.ID, nil, &Wrong{Code: unknownMethod, Message: "not known"})
		}
	}
}

// updated follows what it writes.
func (s protocolOf) updated(params jsontext.Value) {
	var is struct {
		Session string `json:"sessionId"`
		Update  struct {
			Kind    string            `json:"sessionUpdate"`
			Content jsontext.Value    `json:"content"` // of a text, a block, and of a tool, a list
			Options []discoveryOption `json:"configOptions"`
		} `json:"update"`
	}
	if json.Unmarshal(params, &is) != nil {
		return
	}
	s.reading.Lock()
	if is.Update.Kind == "tool_call" || is.Update.Kind == "tool_call_update" {
		s.noted(params)
	}
	if is.Session != s.session { // such as of an agent that it started itself
		s.reading.Unlock()
		return
	}
	switch is.Update.Kind {
	case "agent_message_chunk":
		var block struct {
			Text string `json:"text"`
		}
		if json.Unmarshal(is.Update.Content, &block) == nil && s.text.Len() < 1<<20 {
			s.text.WriteString(block.Text)
		}
	case "tool_call":
		if text := strings.TrimSpace(s.text.String()); text != "" {
			s.last = text
		}
		s.text.Reset()
	case "config_option_update":
		if len(is.Update.Options) > 0 {
			_, model, _, effort := extractSessionConfig(is.Update.Options, sessionModels{})
			if model != "" || effort != "" {
				var next chat.Runtime
				if s.runtime != nil {
					next = *s.runtime
				}
				if model != "" {
					next.Model = model
				}
				if effort != "" {
					next.Effort = effort
				}
				s.runtime = &next
			}
		}
	}
	s.reading.Unlock()
}

// noted keeps what the agent says about a use of a tool, because a question about it later can leave that out. s.reading is held.
func (s protocolOf) noted(params jsontext.Value) {
	var is struct {
		Update Use `json:"update"`
	}
	if json.Unmarshal(params, &is) != nil || is.Update.ID == "" {
		return
	}
	if s.uses == nil {
		s.uses = map[string]Use{}
	}
	u := is.Update
	if u.Status == "completed" || u.Status == "failed" {
		delete(s.uses, u.ID)
		return
	}
	s.uses[u.ID] = s.uses[u.ID].with(u)
}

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
	if (isChat || s.Job.Preflight) && (s.Job.Policy != nil || s.Job.Refine != nil) {
		var choice protocol.RoleChoice
		if s.Job.Policy != nil {
			choice = s.Job.Policy.Choice(s.Job.Kind.ID, role)
		}
		if s.Job.Refine != nil {
			if s.Job.Refine.Model != nil {
				choice.Model = s.Job.Refine.Model
			}
			if s.Job.Refine.Effort != "" {
				choice.Effort = s.Job.Refine.Effort
			}
		}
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
				modelOptID, observedModel, effortOptID, observedEffort = extractSessionConfig(options, models)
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
				modelOptID, observedModel, effortOptID, observedEffort = extractSessionConfig(options, models)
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
			run, gen := s.CurrentRun(), s.Job.Generation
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
					Parent:          s.Job.Parent,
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
