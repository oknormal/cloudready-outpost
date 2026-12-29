package acp

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"slices"
	"sync"

	"github.com/oknormal/cloudready-outpost/internal/keep"
)

// wants is what the agent asks permission for. What it says about that is information: the exact command, or the files, count, and not its title.
type wants struct {
	Session string `json:"sessionId"`
	Tool    struct {
		Kind      string `json:"kind"`
		Title     string `json:"title"`
		Locations []struct {
			Path string `json:"path"`
		} `json:"locations"`
		Input jsontext.Value `json:"rawInput"`
	} `json:"toolCall"`
	Options []option `json:"options"`
}

type option struct {
	ID   string `json:"optionId"`
	Kind string `json:"kind"`
}

// choice gives the first option of these kinds. An answer for always is never given: the agent would keep it, whatever the person changes later.
func (w wants) choice(kinds ...string) (string, bool) {
	for _, kind := range kinds {
		if i := slices.IndexFunc(w.Options, func(o option) bool { return o.Kind == kind }); i >= 0 {
			return w.Options[i].ID, true
		}
	}
	return "", false
}

// permission answers a request. That can take as long as the person does, so it is on the side.
func (s *session) permission(ctx context.Context, l line, working *sync.WaitGroup) {
	ctx, stop := context.WithCancel(ctx)
	id := string(l.ID)
	s.reading.Lock()
	s.open[id] = stop
	s.reading.Unlock()
	working.Go(func() {
		defer func() {
			s.reading.Lock()
			delete(s.open, id)
			s.reading.Unlock()
			stop()
		}()
		var w wants
		chosen, ok := "", false
		if json.Unmarshal(l.Params, &w) == nil {
			v := s.decide(ctx, w)
			if v.Allow {
				chosen, ok = w.choice("allow_once")
			} else {
				if ctx.Err() == nil {
					s.Host.Log("Refused %q: %s", w.Tool.Title, v.Why)
				}
				chosen, ok = w.choice("reject_once")
			}
		}
		if ctx.Err() != nil || !ok {
			s.talk.answer(l.ID, map[string]any{"outcome": map[string]any{"outcome": "cancelled"}}, nil)
			return
		}
		s.talk.answer(l.ID, map[string]any{"outcome": map[string]any{"outcome": "selected", "optionId": chosen}}, nil)
	})
}

// withdraw takes back every question that is open, because its turn is over.
func (s *session) withdraw() {
	s.reading.Lock()
	defer s.reading.Unlock()
	for _, stop := range s.open {
		stop()
	}
}

// decide says whether it may do that. agents.Keeps only lets one of these start where all is allowed, so what isn't known is allowed too.
func (s *session) decide(ctx context.Context, w wants) keep.Verdict {
	switch w.Tool.Kind {
	case "execute":
		var in struct {
			Command jsontext.Value `json:"command"`
		}
		var command string
		if json.Unmarshal(w.Tool.Input, &in) == nil && json.Unmarshal(in.Command, &command) == nil {
			return s.Command(ctx, keep.Bash, command, true)
		}
	case "edit", "delete", "move":
		for _, at := range w.Tool.Locations {
			if v := s.File(ctx, at.Path, true); !v.Allow {
				return v
			}
		}
	}
	return keep.Verdict{Allow: true}
}
