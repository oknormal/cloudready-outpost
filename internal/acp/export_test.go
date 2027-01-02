package acp

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/keep"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

// For the tests of another Way, which are in a package of their own.

type Try = try

func Computer(t *testing.T, boxed bool) *Try                 { return computer(t, boxed) }
func Both(t *testing.T, test func(t *testing.T, boxed bool)) { both(t, test) }
func Closed(said string) bool                                { return closed(said) }
func (r *try) Home() string                                  { return r.home }
func (r *try) Folder() string                                { return r.folder }
func (r *try) Write(path, text string)                       { r.write(path, text) }
func (r *try) Start()                                        { r.start() }
func (r *try) Answers(part string) string                    { return r.answers(part) }
func (r *try) Questions() string                             { return r.questions() }
func (r *try) Logged() string                                { return r.logged() }
func (r *try) May0() *protocol.Permissions                   { return &r.job.Settings.Permissions }
func (r *try) Asks()                                         { r.job.Kind.Can.Asks, r.says = protocol.Does, "yes" }
func (r *try) Says(yes string)                               { r.mu.Lock(); defer r.mu.Unlock(); r.says = yes }
func (r *try) Needed() string                                { r.mu.Lock(); defer r.mu.Unlock(); return strings.Join(r.needs, "\n") }
func (r *try) Until() time.Time                              { r.mu.Lock(); defer r.mu.Unlock(); return r.until }
func (r *try) Ends() error                                   { return r.ends() }
func (r *try) Busy() bool                                    { return r.busy() }
func (r *try) Sessions() []string                            { r.mu.Lock(); defer r.mu.Unlock(); return slices.Clone(r.sessions) }

// Tells says something while it works, and Stops is the button for that.
func (r *try) Tells(text string) { r.Say(text); r.sent <- struct{}{} }
func (r *try) Stops()            { r.now <- struct{}{} }

// Again starts it once more, to go on with what it did, as after a restart of Outpost.
func (r *try) Again() {
	r.stop()
	r.ends()
	r.Gone(r.T)
	r.job.Resume, r.job.Address = r.Sessions()[0], r.Address("ANOTHERKEY")
	r.start()
}
func (r *try) Test(doing func(string)) (agents.Found, error) {
	return r.runner.Test(r.Context(), r.job, doing)
}
func (r *try) Codex(k settings.Kind, env []string, way func(*Session) Way) {
	r.job.Kind, r.runner.Env, r.runner.Speaks = k, env, way
}

// Is makes it another agent with a runner of its own.
func (r *try) Is(k settings.Kind, runner *Runner) { r.job.Kind, r.runner = k, runner }
func (r *try) Job() *agents.Job                   { return &r.job }
func (r *try) Keeper() *keep.Keeper               { return r.runner.Keeper }
func (r *try) Helps(prompt string) (string, error) {
	return r.helps(prompt)
}

// Over is how it ended, when it did.
func (r *try) Over() error {
	select {
	case err := <-r.over:
		r.over = nil
		return err
	default:
		return nil
	}
}

func (r *try) Verify() error                         { return r.runner.Verify(r.Context(), r.job, r) }
func (r *try) Discover() (protocol.Inventory, error) { return r.runner.Discover(r.Context(), r.job, r) }

// Settled is the host of an agent of the person, which can propose settings.
type Settled struct {
	*try
	Came chan string // what it hears before the next message
}

func (r *try) Settled() *Settled {
	s := &Settled{r, make(chan string, 1)}
	r.host = s
	return s
}

func (s *Settled) Settings() (string, error)                 { return "push-main: ask", nil }
func (s *Settled) Propose([]settings.Wanted) (string, error) { return "proposal_x", nil }
func (s *Settled) Wait(_ context.Context, id string) (string, bool, error) {
	return "The person changed it: " + id, false, nil
}
func (s *Settled) Proposed() string {
	select {
	case said := <-s.Came:
		return said
	default:
		return ""
	}
}

// Proposes tries all of that with an agent that runs.
func (s *Settled) Proposes() {
	s.Helper()
	s.Say(`quill tool outpost settings {}`)
	s.answers("push-main: ask")
	s.Say(`quill tool outpost propose_settings {"setting":"push-main","value":"allow"}`)
	s.answers("The person changed it: proposal_x")
	s.Came <- "quill say CHANGED"
	s.Say("quill say NEXT")
	s.answers("NEXT")
	s.Say("quill say LAST")
	s.answers("LAST")
	if said := strings.Join(s.Said(), "\n"); strings.Count(said, "CHANGED") != 1 || strings.Index(said, "CHANGED") > strings.Index(said, "NEXT") {
		s.Error(said)
	}
}
