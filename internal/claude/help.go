package claude

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/keep"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
)

// Help has Claude Code do something for another agent: one message, and the end of that turn. All that holds it is the same as for a chat, which it doesn't have.
func (r *Runner) Help(ctx context.Context, job agents.Job, host agents.Host, prompt string) (said string, err error) {
	if err := job.CheckLegacy(ctx); err != nil {
		return "", err
	}
	if job.PolicyRequired() {
		return "", agents.PolicyUnsupported(job, "Claude Code cannot yet verify this personal model policy")
	}
	defer r.Uses()()
	defer func() {
		if err != nil && ctx.Err() != nil { // what was being started says something else then
			err = ctx.Err()
		}
	}()
	program, err := find()
	if err != nil {
		return "", err
	}
	if _, err := ready(ctx, program, r.Env); err != nil {
		return "", err
	}
	place, err := r.NewPlace(ctx, job, host)
	if err != nil {
		return "", err
	}
	defer place.End()
	s := &session{Agent: place.Agent(""), runner: r, program: program, asks: keep.Asked(job, prompt), waiting: map[string]chan response{}, open: map[string]context.CancelFunc{},
		tools: map[string]*use{}, needs: map[protocol.Need]func(){}}
	if err := s.run(ctx, place.Work); err != nil {
		return "", err
	}
	return s.answers, nil
}

// help is follow for that.
func (s *session) help(ctx context.Context, lines <-chan message, ended chan error, said *keep.Tail, working *sync.WaitGroup) error {
	s.send(map[string]any{"type": "control_request", "request_id": keep.Own, "request": map[string]any{"subtype": "initialize", "sdkMcpServers": []string{keep.Own},
		"supportedDialogKinds": []string{flagged}}})
	s.news = news{front: map[string]string{}, runs: map[string]bool{}}
	s.say(s.asks)
	begun := time.NewTimer(begins)
	defer begun.Stop()
	broken := make(chan error, 1)
	failed := "" // the error of the last thing that it said
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case err := <-broken:
			return err
		case <-begun.C:
			return fmt.Errorf("it didn't begin: %s", said)
		case m, ok := <-lines:
			if !ok { // it ended, or nobody hears it any more
				select {
				case err := <-ended:
					ended <- err // for the one who waits for the end
					return why(err, said)
				case <-time.After(10 * time.Second):
					return errors.New("it closed its output")
				}
			}
			switch m.Type {
			case "control_request":
				if !s.asked(ctx, m, broken, working) {
					s.Host.Log("Claude Code asked for something that Outpost doesn't know: %q %q", m.Request.Subtype, m.Request.Dialog)
				}
			case "control_cancel_request":
				s.mu.Lock()
				if stop := s.open[m.RequestID]; stop != nil {
					stop()
				}
				s.mu.Unlock()
			case "system":
				if m.Subtype == "init" {
					begun.Stop()
					if err := gone(s.written); err != nil {
						s.Host.Log("The file with its instructions is still there: %v", err)
					}
					var has []string
					if json.Unmarshal(m.Tools, &has) == nil && slices.Contains(has, "PowerShell") && !slices.Contains(has, "Bash") {
						s.UsesPowerShell(true)
					}
				} else if m.Subtype == "model_refusal_fallback" {
					s.Host.Log("The safeguards of Claude flagged a message, and Claude Code switched from %s to %s", m.Original, m.Fallback)
				}
			case "rate_limit_event":
				s.limit = m.Limit
			case "assistant", "user":
				if string(m.Error) == `"authentication_failed"` {
					return notLoggedIn()
				}
				if m.Parent == "" {
					failed = word(m.Error)
				}
				s.used(ctx, m, broken, working)
			case "result":
				s.appeared()
				s.answers = word(m.Result)
				switch {
				case m.IsError && s.limited(m, failed):
					return &agents.Failure{Reason: protocol.Limit, Err: fmt.Errorf("a usage limit: %s", m.Result)}
				case m.IsError || s.wasKept():
					return &agents.Said{Text: s.answers}
				case s.answers == "":
					return &agents.Said{Text: "It ended its turn and said nothing."}
				}
				return nil
			}
		}
	}
}
