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

// Opened says which session it has. A new one heard nothing yet.
func (s *Session) Opened(id string, fresh bool) {
	s.reading.Lock()
	defer s.reading.Unlock()
	s.session, s.fresh = id, fresh
}

// RunsWith records what the client reported for the session it just opened.
func (s *Session) RunsWith(runtime chat.Runtime) { s.runtime = &runtime }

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
	err := s.Ask(ctx, "session/prompt", map[string]any{"sessionId": s.session, "prompt": prompt}, &end)
	return end.Why, err
}

func (s protocolOf) Cancel(context.Context) {
	s.Tell("session/cancel", map[string]any{"sessionId": s.session})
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
	s.pictures, s.version = is.Can.Prompts.Image, is.Agent.Version
	servers, err := s.servers()
	if err != nil {
		return err
	}
	session := map[string]any{"cwd": s.Project.Now(), "mcpServers": servers}
	if s.session != "" {
		how := ""
		if len(is.Can.Sessions.Resume) > 0 && !slices.Contains([]string{"null", "false"}, string(is.Can.Sessions.Resume)) {
			how = "session/resume"
		} else if is.Can.Load { // it tells all that was said again, which nobody needs
			how = "session/load"
		}
		if how != "" {
			session["sessionId"] = s.session
			err := s.talk.ask(ctx, how, session, nil)
			if err == nil {
				return nil
			}
			var no *Wrong
			if !errors.As(err, &no) || no.Code == NeedsLogin {
				return err
			}
			s.Host.Log("%s can't go on with its session, so it starts anew: %v", s.Job.Kind.Name, err)
			delete(session, "sessionId")
		}
	}
	var made struct {
		ID string `json:"sessionId"`
	}
	if err := s.talk.ask(ctx, "session/new", session, &made); err != nil {
		return err
	}
	if made.ID == "" {
		return errors.New("it opened no session")
	}
	s.Opened(made.ID, true)
	return nil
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
			Kind    string         `json:"sessionUpdate"`
			Content jsontext.Value `json:"content"` // of a text, a block, and of a tool, a list
		} `json:"update"`
	}
	if json.Unmarshal(params, &is) != nil {
		return
	}
	s.reading.Lock()
	defer s.reading.Unlock()
	if is.Update.Kind == "tool_call" || is.Update.Kind == "tool_call_update" {
		s.noted(params)
	}
	if is.Session != s.session { // such as of an agent that it started itself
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
	}
}

// noted keeps what the agent says about a use of a tool, because a question about it later can leave that out. s.reading is held.
func (s protocolOf) noted(params jsontext.Value) {
	var is struct {
		Update Use `json:"update"`
	}
	if json.Unmarshal(params, &is) != nil || is.Update.ID == "" {
		return
	}
	u := is.Update
	if u.Status == "completed" || u.Status == "failed" {
		delete(s.uses, u.ID)
		return
	}
	s.uses[u.ID] = s.uses[u.ID].with(u)
}

// Discover reads ACP's initial configuration without sending a prompt. Available
// values are useful inventory, but ACP alone does not prove the actual runtime.
func (s protocolOf) Discover(ctx context.Context) (protocol.Inventory, error) {
	var init can
	if err := s.Ask(ctx, "initialize", map[string]any{"protocolVersion": speaks, "clientInfo": map[string]any{"name": keep.Own, "title": "Outpost", "version": s.runner.Version}, "clientCapabilities": map[string]any{"fs": map[string]any{"readTextFile": false, "writeTextFile": false}, "terminal": false}}, &init); err != nil {
		return protocol.Inventory{}, errors.New("The agent could not initialize discovery")
	}
	if init.Version != speaks {
		return protocol.Inventory{}, errors.New("The agent speaks an unsupported ACP version")
	}
	var made struct {
		ID      string            `json:"sessionId"`
		Options []discoveryOption `json:"configOptions"`
		Models  struct {
			Available []struct {
				ID   string `json:"modelId"`
				Name string `json:"name"`
			} `json:"availableModels"`
		} `json:"models"`
	}
	if err := s.Ask(ctx, "session/new", map[string]any{"cwd": s.Project.Now(), "mcpServers": []any{}}, &made); err != nil || made.ID == "" {
		return protocol.Inventory{}, errors.New("The agent could not open a discovery session")
	}
	inventory := acpInventory(made.Options)
	if len(inventory.Models) == 0 {
		for _, m := range made.Models.Available {
			inventory.Models = append(inventory.Models, protocol.ModelEntry{ID: m.ID, Name: m.Name})
		}
	}
	return inventory, nil
}

type discoveryItem struct {
	Value   string          `json:"value"`
	Name    string          `json:"name"`
	Options []discoveryItem `json:"options"`
}
type discoveryOption struct {
	Category string          `json:"category"`
	Current  string          `json:"currentValue"`
	Options  []discoveryItem `json:"options"`
}

func acpInventory(options []discoveryOption) protocol.Inventory {
	result := protocol.Inventory{Models: []protocol.ModelEntry{}, ModelReason: "This agent cannot yet verify the actual model before work", EffortReason: "This agent cannot yet verify the actual effort before work"}
	var current string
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
	for _, option := range options {
		switch option.Category {
		case "model":
			current = option.Current
			visit(option.Options, func(item discoveryItem) {
				result.Models = append(result.Models, protocol.ModelEntry{ID: item.Value, Name: item.Name})
			})
		case "thought_level":
			visit(option.Options, func(item discoveryItem) { efforts = append(efforts, item.Value) })
		}
	}
	// Effort options describe the current session's model; other models may differ.
	for i := range result.Models {
		if result.Models[i].ID == current {
			result.Models[i].Efforts = efforts
		}
	}
	return result
}
