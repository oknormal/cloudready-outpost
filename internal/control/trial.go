package control

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/ask"
	"github.com/oknormal/cloudready-outpost/internal/known"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/sandbox"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

// Agents that Outpost has no code for are tested before they count: when the person adds or turns on one, and before the next chat when its program or the sandbox
// is another one since then. Only one test runs at a time.

// Step is where a Trial is.
type Step string

const (
	Testing Step = "testing"
	// Asking waits for AnswerTrial, about Trial.Website.
	Asking Step = "asking"
	// Works waits for KeepTrial, when the agent isn't turned on yet.
	Works Step = "works"
	// LoggedOut is one that wants a login first. HowToLogIn has what to do.
	LoggedOut Step = "logged-out"
	// Unfit is a command that can't be used, and Broken anything else that ended the test. Said is what the program wrote.
	Unfit  Step = "unfit"
	Broken Step = "broken"
)

// Trial is the test of one agent that the person wants to add, to turn on, or to look at again. It stays until EndTrial.
type Trial struct {
	ID   string        `json:"id"`
	Kind settings.Kind `json:"kind"` // with what the test found
	Step Step          `json:"step"`
	// Doing is what it looks at now.
	Doing  string             `json:"doing"`
	Checks []agents.TestCheck `json:"checks,omitempty"`
	// New says that it isn't on the list yet, and Off that it isn't turned on.
	New bool `json:"new"`
	Off bool `json:"off"`
	// Cant is the permission that can't be kept with what the test found, or empty.
	Cant       protocol.Asked `json:"cant"`
	HowToLogIn string         `json:"howToLogIn"`
	Website    string         `json:"website"`
	Terminal   bool           `json:"terminal"` // it wants one
	Replies    bool           `json:"replies"`  // of Unfit: it doesn't answer a message either
	Said       string         `json:"said"`
}

type trying struct {
	Trial
	keep     bool // it is turned on without another question when it works
	stop     context.CancelFunc
	answered chan bool
	asked    time.Time // about Trial.Website
	over     chan struct{}
}

var (
	errTesting = errors.New("another agent is being tested")
	errNoTrial = errors.New("that test isn't there any more")
)

// Try begins to test an agent. One that isn't on the list comes on it with KeepTrial, or with keep as soon as it works. A test before it that is over is gone then.
func (c *Control) Try(kind settings.Kind, keep bool, where string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.try(kind, keep, where)
}

func (c *Control) try(kind settings.Kind, keep bool, where string) error {
	if c.ending {
		return errors.New("Outpost is ending")
	}
	if c.broken != nil {
		return c.broken
	}
	if c.trial != nil && slices.Contains([]Step{Testing, Asking}, c.trial.Step) {
		return errTesting
	}
	if kind.Way == settings.WayOwn {
		return fmt.Errorf("%s needs no test", kind.Name)
	}
	if err := Fits(kind, c.sandbox(c.settings)); err != nil {
		return err
	}
	t := &trying{Trial: Trial{ID: "trial_" + strings.ToLower(rand.Text()), Kind: kind, Step: Testing, New: true, Off: true}, keep: keep, answered: make(chan bool, 1), over: make(chan struct{})}
	for _, k := range c.kinds {
		if k.ID == kind.ID {
			t.New, t.Off = false, !k.On
		} else if strings.EqualFold(k.Name, kind.Name) {
			return fmt.Errorf("there is an agent with the name %q already", k.Name)
		}
	}
	ctx, stop := context.WithCancel(c.life)
	t.stop, c.trial = stop, t
	c.log("Testing %s, %s: %s", kind.Name, where, settings.Line(kind.Command))
	c.tell()
	c.working.Go(func() {
		defer close(t.over)
		defer stop()
		c.tests(ctx, t)
	})
	return nil
}

// TryAgain tests one of the list or one that was found, by its id.
func (c *Control) TryAgain(id string, keep bool, where string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	k := settings.KindOf(slices.Concat(c.kinds, c.finds), cmp.Or(id, "?"))
	if k == nil {
		return fmt.Errorf("there is no agent %q", id)
	}
	return c.try(*k, keep, where)
}

// Fits says why a command can't be used with this sandbox before anything is started.
func Fits(kind settings.Kind, sandboxed protocol.Sandbox) error {
	if shell := sandbox.Shell(kind.Command[0]); shell != "" && sandboxed == protocol.SandboxOn {
		return fmt.Errorf("%s is a script for %s. In the sandbox, that can’t reach the login of the agent. Name the program that the script starts", settings.Show(kind.Command[0]), shell)
	}
	return nil
}

// Added is an agent that the person described in the window: the command as they typed it, what it is called, and the folder with its login, if they named one.
func (c *Control) Added(command, name, login, where string) error {
	words, err := settings.Words(command)
	if err != nil {
		return err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	kind, err := c.config.Store.NewKind(name, settings.WayACP, words, login, home)
	if err != nil {
		return err
	}
	if kind, err = known.Typed(kind); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if k := settings.KindOf(c.kinds, kind.ID); k != nil {
		return fmt.Errorf("there is an agent with the name %q already", k.Name)
	}
	return c.try(kind, false, where)
}

// ChangeKind changes one of the list, see settings.ChangeKind.
func (c *Control) ChangeKind(id, what, where string) error {
	return c.ChangeKinds(id+" "+what+", "+where, func(all []settings.Kind) ([]settings.Kind, error) {
		_, err := settings.ChangeKind(&all, id, what)
		return all, err
	})
}

// tests is the test from its start to what came of it.
func (c *Control) tests(ctx context.Context, t *trying) {
	change := func(f func()) {
		c.mu.Lock()
		defer c.mu.Unlock()
		f()
		c.tell()
	}
	kind, closed := t.Kind, []string{}
	check := func(check agents.TestCheck) {
		change(func() {
			// Copy on update: a State handed to another goroutine keeps its snapshot.
			t.Checks = slices.Clone(t.Checks)
			if i := slices.IndexFunc(t.Checks, func(c agents.TestCheck) bool { return c.ID == check.ID }); i >= 0 {
				t.Checks[i] = check
			} else {
				t.Checks = append(t.Checks, check)
			}
		})
	}
	for {
		change(func() { t.Checks = nil; t.Doing = "" })
		found, print, err := c.test(ctx, kind, func(doing string) { change(func() { t.Doing = doing }) }, check)
		opened := false
		for _, site := range found.Refused {
			// Those that it can do without aren't worth a question
			if ctx.Err() != nil || err == nil && found.Can.Tools == protocol.Does || slices.Contains(closed, site) || slices.Contains(kind.Websites, site) {
				continue
			}
			change(func() { t.Step, t.Website, t.asked = Asking, site, time.Now() })
			select {
			case <-ctx.Done():
				return
			case yes := <-t.answered:
				if yes {
					kind.Websites, opened = append(slices.Clone(kind.Websites), site), true
					c.log("%s can open %s", kind.Name, site)
				} else {
					closed = append(closed, site)
				}
			}
		}
		if ctx.Err() != nil {
			return
		}
		if !opened {
			c.tried(t, tested(kind, found, print), err)
			return
		}
	}
}

// tried says what came of it.
func (c *Control) tried(t *trying, kind settings.Kind, err error) {
	c.mu.Lock()
	t.Kind = kind
	t.Checks = slices.Clone(t.Checks)
	for i := range t.Checks {
		check := &t.Checks[i]
		if check.State == "active" {
			if err != nil {
				check.State, check.Detail = "failed", err.Error()
			} else {
				check.State, check.Detail = "unknown", "The test did not report a result."
			}
		} else if check.State == "pending" {
			check.State, check.Detail = "unknown", "Not tested."
		}
	}
	var failure *agents.Failure
	var unfit *agents.Unfit
	switch {
	case err == nil:
		t.Step = Works
		if cant := agents.Keeps(kind, c.settings, c.sandbox(c.settings), ""); cant != nil {
			t.Cant = cant.Permission
		}
	case errors.As(err, &failure) && failure.Reason == protocol.NotLoggedIn:
		t.Step, t.HowToLogIn = LoggedOut, known.HowToLogIn(kind)
	case errors.As(err, &unfit):
		t.Step, t.Terminal, t.Replies, t.Said = Unfit, unfit.Terminal, unfit.Way == settings.WayReplies, unfit.Said
	default:
		t.Step, t.Said = Broken, err.Error()
	}
	if err != nil {
		c.log("The test of %s: %v", kind.Name, err)
		if !t.New {
			c.cannot(kind, err)
		}
	} else {
		c.log("Tested %s %s: tools %s, asks %s, resume %s", kind.Name, kind.Version, kind.Can.Tools, kind.Can.Asks, kind.Can.Resume)
	}
	keeps := t.Step == Works && (t.keep || !t.Off)
	c.tell()
	c.mu.Unlock()
	if keeps {
		if err := c.keepTrial(t); err != nil {
			c.mu.Lock()
			defer c.mu.Unlock()
			t.Step, t.Said = Broken, err.Error()
			c.tell()
		}
	}
}

// cannot remembers that one isn't ready because of what a test said, until something of it is different.
func (c *Control) cannot(kind settings.Kind, err error) {
	var failure *agents.Failure
	var unfit *agents.Unfit
	switch {
	case errors.As(err, &failure) && failure.Reason == protocol.NotLoggedIn:
		c.is(kind.ID, doing{state: protocol.NeedsLogin, mark: mark(kind)})
	case errors.As(err, &unfit):
		c.is(kind.ID, doing{state: protocol.CantStart, mark: mark(kind)})
	}
}

// mark is another one when the program changed, or when somebody logged in.
func mark(kind settings.Kind) string {
	if kind.Way == settings.WayOwn {
		return ""
	}
	is, _ := agents.Print(kind, "")
	return is.Print + " " + known.Stamp(kind)
}

// tested is an agent with what a test found.
func tested(kind settings.Kind, found agents.Found, print settings.Tested) settings.Kind {
	kind.Can, kind.Tested, kind.Way, kind.Message = found.Can, &print, cmp.Or(found.Way, kind.Way), cmp.Or(found.Message, kind.Message)
	kind.Version = cmp.Or(protocol.Line(found.Version, 40), kind.Version)
	return kind
}

// AnswerTrial is whether the agent of this test can open a website. It only counts while Trial.Website is that one: the question can be open in two places.
func (c *Control) AnswerTrial(id, website string, yes bool) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	t := c.trial
	if t == nil || t.ID != id || t.Step != Asking || t.Website != website {
		return errNoTrial
	}
	t.Step, t.Website = Testing, ""
	t.answered <- yes
	c.tell()
	return nil
}

// KeepTrial turns the agent of this test on.
func (c *Control) KeepTrial(id string) error {
	c.mu.Lock()
	t := c.trial
	if t == nil || t.ID != id || t.Step != Works {
		c.mu.Unlock()
		return errNoTrial
	}
	c.mu.Unlock()
	if err := c.keepTrial(t); err != nil {
		return err
	}
	return c.EndTrial(id)
}

func (c *Control) keepTrial(t *trying) error {
	c.mu.Lock()
	kind := t.Kind
	c.mu.Unlock()
	if err := c.ChangeKinds(kind.Name+" is on, after a test", func(all []settings.Kind) ([]settings.Kind, error) {
		if k := settings.KindOf(all, kind.ID); k != nil {
			if !slices.Equal(k.Command, kind.Command) {
				return nil, fmt.Errorf("%s has another command by now", k.Name)
			}
			k.On, k.Version, k.Can, k.Tested, k.Websites, k.Way, k.Message = true, kind.Version, kind.Can, kind.Tested, kind.Websites, kind.Way, kind.Message
			return all, nil
		}
		kind.On = true
		return append(all, kind), nil
	}); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	t.New, t.Off = false, false
	c.is(kind.ID, doing{}) // its turns worked, so it isn't at a limit either
	c.tell()
	return nil
}

// EndTrial stops this test, or takes away what it said.
func (c *Control) EndTrial(id string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.trial == nil || c.trial.ID != id {
		return errNoTrial
	}
	c.trial.stop()
	c.trial = nil
	c.tell()
	return nil
}

// ChangeKinds changes the list of agents on behalf of the person at this computer.
func (c *Control) ChangeKinds(what string, change func([]settings.Kind) ([]settings.Kind, error)) error {
	if _, err := c.config.Store.ChangeKinds(change); err != nil {
		c.log("The list of agents couldn't be changed: %v", err)
		return err
	}
	c.log("Changed the agents: %s", what)
	c.Reload()
	return nil
}

// test is one test, when no other one runs.
func (c *Control) test(ctx context.Context, kind settings.Kind, doing func(string), checks ...func(agents.TestCheck)) (found agents.Found, print settings.Tested, err error) {
	select {
	case c.testing <- struct{}{}:
		defer func() { <-c.testing }()
	case <-ctx.Done():
		return found, print, ctx.Err()
	}
	return c.testNow(ctx, kind, doing, checks...)
}

func (c *Control) testNow(ctx context.Context, kind settings.Kind, doing func(string), checks ...func(agents.TestCheck)) (found agents.Found, print settings.Tested, err error) {
	found.Can = settings.Untried()
	tester, ok := c.config.Runner.(agents.Tester)
	if !ok {
		return found, print, errors.New("this Outpost can't test agents")
	}
	s := c.now()
	if cant := agents.Keeps(asking(kind), s, c.sandbox(s), ""); cant != nil { // such as on a system where it can't run at all
		return found, print, cant
	}
	if print, err = agents.Print(kind, c.sandbox(s)); err != nil {
		return found, print, &agents.Failure{Reason: protocol.NotInstalled, Err: err}
	}
	job := agents.Job{Start: "test", Kind: kind, Product: protocol.Product{ID: "test", Name: "Test"}, Settings: s, Sandbox: c.sandbox(s)}
	if len(checks) > 0 {
		job.TestCheck = checks[0]
	}
	found, err = tester.Test(ctx, job, doing)
	return found, print, err
}

// asking is this agent if it asks.
func asking(k settings.Kind) settings.Kind {
	k.Can.Asks = protocol.Does
	return k
}

// stale says that nobody knows what this agent can do now: it was never tested, or it is another program since then, or has another sandbox.
func (c *Control) stale(k settings.Kind, sandbox protocol.Sandbox) (now settings.Tested, stale bool) {
	if _, ok := c.config.Runner.(agents.Tester); !ok || k.Way == settings.WayOwn {
		return now, false
	}
	now, err := agents.Print(k, sandbox)
	return now, err == nil && (k.Tested == nil || *k.Tested != now)
}

// ready tests an agent before it starts, when that is due. What it can do counts then for all that it may.
func (c *Control) ready(ctx context.Context, a *agent) error {
	is := func() (settings.Kind, settings.Tested, bool) {
		c.mu.Lock()
		defer c.mu.Unlock()
		if k := settings.KindOf(c.kinds, a.kind.ID); k != nil && slices.Equal(k.Command, a.kind.Command) {
			a.kind = *k
		}
		now, stale := c.stale(a.kind, c.sandbox(a.settings))
		return a.kind, now, stale
	}
	if _, _, stale := is(); !stale {
		return nil
	}
	select {
	case c.testing <- struct{}{}:
		defer func() { <-c.testing }()
	case <-ctx.Done():
		return ctx.Err()
	}
	kind, now, stale := is() // the one before can have tested it
	if stale {
		if kind.Tested != nil && agents.Elsewhere(*kind.Tested, now) {
			if err := c.same(ctx, kind, now); err != nil {
				return err
			}
		}
		c.log("Testing %s before it starts, because it is new, or something of it is", kind.Name)
		found, print, err := c.testNow(ctx, kind, func(string) {})
		if ctx.Err() != nil {
			return ctx.Err()
		}
		var failure *agents.Failure
		var unfit *agents.Unfit
		if errors.As(err, &failure) || errors.As(err, &unfit) {
			c.mu.Lock()
			c.cannot(kind, err)
			c.mu.Unlock()
			return err
		}
		if kind.Can = found.Can; err != nil { // what it did until then counts for this start, and the next one tests it again
			c.log("The test of %s: %v", kind.Name, err)
		} else {
			kind = tested(kind, found, print)
			c.log("Tested %s %s: tools %s, asks %s, resume %s", kind.Name, kind.Version, kind.Can.Tools, kind.Can.Asks, kind.Can.Resume)
			if err := c.ChangeKinds("what "+kind.Name+" can do, after a test", func(all []settings.Kind) ([]settings.Kind, error) {
				if k := settings.KindOf(all, kind.ID); k != nil && slices.Equal(k.Command, kind.Command) {
					k.Version, k.Can, k.Tested, k.Way, k.Message = kind.Version, kind.Can, kind.Tested, kind.Way, kind.Message
				}
				return all, nil
			}); err != nil {
				return err
			}
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	a.kind = kind
	if cant := agents.Keeps(kind, a.settings, c.sandbox(a.settings), a.by); cant != nil {
		return cant
	}
	return nil
}

// same asks whether a program that is in another place now is still that agent. Without a yes, it isn't started.
func (c *Control) same(ctx context.Context, kind settings.Kind, now settings.Tested) error {
	yes, err := ask.No, error(nil)
	if c.config.Desktop != nil {
		yes, err = c.config.Desktop.Ask(ctx, ask.Question{Title: fmt.Sprintf("Is this still %s?", kind.Name), Yes: "Yes, start it", No: "No", Exact: true,
			Text: fmt.Sprintf("%s\n\nThe program of %s was %s until now. A chat wants to start it.", now.Program, kind.Name, kind.Tested.Program)})
	}
	if yes == ask.Yes {
		return nil
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return errors.Join(fmt.Errorf("the program of %s is another one now, %s, and nobody said that it is right. If it is, run: outpost agents test %s", kind.Name, now.Program, kind.ID), err)
}

// finding looks which agents are installed that aren't on the list, and tells the person about each once. It starts none.
func (c *Control) finding() {
	if c.config.Find == nil {
		return
	}
	c.mu.Lock()
	c.findingNow = true
	c.tell()
	has := slices.Clone(c.kinds)
	c.mu.Unlock()
	found := c.config.Find(has)
	c.mu.Lock()
	// A test may have saved a choice while discovery was outside the lock.
	found = unlisted(found, c.kinds)
	c.findingNow = false
	c.foundStatus = "Refresh complete. No changes."

	if !slices.EqualFunc(found, c.finds, func(a, b settings.Kind) bool { return a.ID == b.ID && slices.Equal(a.Command, b.Command) }) {
		c.finds = found
		c.foundStatus = fmt.Sprintf("Refresh complete. %d found agents.", len(found))
	}
	c.tell()
	quiet := c.broken != nil || c.ending
	c.mu.Unlock()
	if quiet || len(found) == 0 {
		return
	}
	ids := []string{}
	for _, k := range found {
		ids = append(ids, k.ID)
	}
	fresh, err := c.config.Store.Offer(ids)
	if err != nil {
		c.log("It can't be remembered which agents were found: %v", err)
		c.mu.Lock()
		c.foundStatus = "Agents were scanned, but discovery notifications could not be saved. Try Refresh again."
		c.tell()
		c.mu.Unlock()
		return
	}
	names := []string{}
	for _, k := range found {
		if slices.Contains(fresh, k.ID) {
			names = append(names, k.Name)
		}
	}
	if len(names) == 0 {
		return
	}
	c.log("Found on this computer: %s", strings.Join(names, ", "))
	if c.config.Desktop == nil {
		return
	}
	c.working.Go(func() {
		c.config.Desktop.Ask(c.life, FoundQuestion(names))
	})
}

// unlisted reconciles a discovery snapshot with choices saved since the scan began.
func unlisted(found, saved []settings.Kind) []settings.Kind {
	return slices.DeleteFunc(slices.Clone(found), func(k settings.Kind) bool {
		return slices.ContainsFunc(saved, func(existing settings.Kind) bool {
			a, b := known.Of(k), known.Of(existing)
			return existing.ID == k.ID || a != nil && b != nil && a.ID == b.ID
		})
	})
}

// FoundQuestion says that agents were found. The answer is in the settings, so nothing follows from a yes but that they open.
func FoundQuestion(names []string) ask.Question {
	q := ask.Question{Title: names[0] + " is on this computer", Text: "Outpost can run it for your chats. It is only used once you turn it on.", Yes: "Look at it", No: "Not now", Listed: true, Page: "agents"}
	if n := len(names); n > 1 {
		q.Title, q.Yes = strings.Join(names[:n-1], ", ")+" and "+names[n-1]+" are on this computer", "Look at them"
		q.Text = "Outpost can run them for your chats. Each is only used once you turn it on."
	}
	return q
}

// LookAgain looks now which agents are installed and ready, because somebody wants to see them.
func (c *Control) LookAgain() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.findingNow && !c.ending {
		signal(c.relook)
	}
}

// RefreshAgents explicitly rescans, coalescing requests while discovery runs.
func (c *Control) RefreshAgents() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.findingNow || c.ending {
		return
	}
	if c.config.Find == nil {
		c.foundStatus = "Discovery is unavailable. Try again after restarting Outpost."
		c.tell()
		return
	}
	c.findingNow = true
	c.foundStatus = "Looking for installed agents…"
	c.tell()
	signal(c.relook)
}
