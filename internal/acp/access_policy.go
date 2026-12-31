package acp

import (
	"context"
	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

// Run the normal permission decision without launching a second Outpost,
// starting a browser, or sending a prompt to a person.
type trialPolicy struct {
	agents.Host
	saved    settings.Settings
	prompted bool
}

func (p *trialPolicy) May() settings.Settings { return p.saved }
func (p *trialPolicy) Ask(context.Context, protocol.Asked, string, string, ...protocol.Why) (agents.Answer, error) {
	p.prompted = true
	return agents.Answer{}, nil
}
func (s *Session) commandPolicy(ctx context.Context, saved protocol.Permissions, command string) string {
	a := s.place.Agent("")
	p := &trialPolicy{Host: a.Host, saved: a.Host.May()}
	p.saved.Permissions = saved
	a.Host = p
	a.Box = s.Box
	v := a.Asked(ctx, command, "")
	if p.prompted {
		return "asked"
	}
	if !v.Allow {
		return "blocked"
	}
	return "passed"
}
