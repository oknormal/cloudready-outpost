package acp

import (
	"cmp"
	"context"
	"errors"
	"sync"

	"github.com/oknormal/cloudready-outpost/internal/bridge"
	"github.com/oknormal/cloudready-outpost/internal/chat"
	"github.com/oknormal/cloudready-outpost/internal/keep"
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
	return s.runID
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
