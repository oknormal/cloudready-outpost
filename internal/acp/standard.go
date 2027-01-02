package acp

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/chat"
	"github.com/oknormal/cloudready-outpost/internal/keep"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
)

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
			if !errors.As(err, &no) || no.Code == NeedsLogin {
				return err
			}
			s.Host.Log("%s can't go on with its session, so it starts anew: %v", s.Job.Kind.Name, err)
			delete(session, "sessionId")
		}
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
