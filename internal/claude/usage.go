package claude

import (
	"encoding/json/v2"

	"github.com/oknormal/cloudready-outpost/internal/chat"
)

type responseID struct{ session, message string }

type responseUsage struct {
	parent string
	tokens *chat.Tokens
}

type childUsage struct {
	known      bool
	observed   bool
	background bool
	ended      bool
	task       string
}

// runUsage counts provider responses, including child responses that can be
// traced through their Agent tool call. Claude's result aggregates overlap
// these measurements and are not used.
type runUsage struct {
	sink      *chat.Usage
	responses map[responseID]responseUsage
	children  map[string]*childUsage
	missing   bool
}

func newRunUsage(sink *chat.Usage) *runUsage {
	return &runUsage{sink: sink, responses: make(map[responseID]responseUsage), children: make(map[string]*childUsage)}
}

func (u *runUsage) child(id string) *childUsage {
	child := u.children[id]
	if child == nil {
		child = &childUsage{}
		u.children[id] = child
	}
	return child
}

func (u *runUsage) observe(m message) {
	switch m.Type {
	case "assistant":
		u.response(m)
		fallthrough
	case "user":
		var blocks []block
		if json.Unmarshal(m.Message.Content, &blocks) == nil {
			u.tools(blocks)
		}
	case "system":
		u.task(m)
	default:
		return
	}
	u.sink.Update(u.tokens(false))
}

func (u *runUsage) response(m message) {
	if m.Session == "" || m.Message.ID == "" {
		u.missing = true
		return
	}
	id := responseID{m.Session, m.Message.ID}
	old, known := u.responses[id]
	if known && old.parent != m.Parent {
		u.missing = true
		return
	}
	if m.Parent != "" {
		u.child(m.Parent).observed = true
	}
	tokens := readResponseUsage(m.Message.Usage)
	if old.tokens != nil {
		if tokens == nil {
			return // Content for an already measured response can repeat without usage.
		}
		if old.tokens.Input != tokens.Input || *old.tokens.Cached != *tokens.Cached {
			u.missing = true
			return
		}
		if old.tokens.Output >= tokens.Output {
			return // Parts of a response can replay its earlier output count.
		}
	}
	u.responses[id] = responseUsage{parent: m.Parent, tokens: tokens}
}

func readResponseUsage(raw []byte) *chat.Tokens {
	var counts struct {
		Input    *int64 `json:"input_tokens"`
		Output   *int64 `json:"output_tokens"`
		Creation int64  `json:"cache_creation_input_tokens"`
		Read     int64  `json:"cache_read_input_tokens"`
	}
	if json.Unmarshal(raw, &counts) != nil || counts.Input == nil || counts.Output == nil {
		return nil
	}
	for _, count := range []int64{*counts.Input, *counts.Output, counts.Creation, counts.Read} {
		if !(chat.Tokens{Input: count}).Valid() {
			return nil
		}
	}
	tokens := chat.Tokens{Input: *counts.Input + counts.Creation + counts.Read, Output: *counts.Output, Cached: &counts.Read}
	if !tokens.Valid() {
		return nil
	}
	return &tokens
}

func (u *runUsage) tools(blocks []block) {
	for _, b := range blocks {
		switch {
		case b.Type == "tool_use" && (b.Name == "Agent" || b.Name == "Task"):
			if b.ID == "" {
				u.missing = true
				continue
			}
			child := u.child(b.ID)
			child.known = true
			var input struct {
				Background bool `json:"run_in_background"`
			}
			if json.Unmarshal(b.Input, &input) == nil {
				child.background = child.background || input.Background
			}
		case b.Type == "tool_result":
			if child := u.children[b.Use]; child != nil && !child.background {
				child.ended = true
			}
		}
	}
}

func (u *runUsage) task(m message) {
	if m.Task == "" {
		return
	}
	if m.Subtype == "task_started" {
		if child := u.children[m.Use]; child != nil {
			child.task = m.Task
			child.background = child.background || m.Background != nil && *m.Background
		}
	}
	if m.Subtype == "task_notification" {
		for _, child := range u.children {
			if child.task == m.Task {
				child.ended = true
			}
		}
	}
}

func (u *runUsage) tokens(final bool) *chat.Tokens {
	if u.missing || len(u.responses) == 0 {
		return nil
	}
	for _, child := range u.children {
		if !child.known || !child.observed || final && !child.ended {
			return nil
		}
	}
	cached := int64(0)
	total := chat.Tokens{Cached: &cached}
	for _, response := range u.responses {
		if response.tokens == nil {
			return nil
		}
		total.Input += response.tokens.Input
		total.Output += response.tokens.Output
		cached += *response.tokens.Cached
		if !total.Valid() {
			return nil
		}
	}
	return &total
}
