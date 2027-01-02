package control

import (
	"context"
	"crypto/rand"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/filter"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

// Refused is how many websites are kept that were refused.
const Refused = 8

// longestWebsite is how long one of them can be. It is never cut, because the start of a name says nothing about whose it is.
const longestWebsite = 60

// ---- What an agent needs

// host is for one program of an agent.
type host struct {
	c   *Control
	a   *agent
	ctx context.Context // ends with the program, and with the agent
	as  settings.Kind   // the one that asks, when that is a helper of the agent
}

// Project is where the agent says that it works now.
func (h host) Project(folder string) error {
	h.c.mu.Lock()
	in, anywhere, elsewhere := h.a.folder, agents.Job{By: h.a.by, Sandbox: h.c.sandbox(h.a.settings)}.Anywhere(), false
	h.c.mu.Unlock()
	found, err := within(in, folder) // the disk can be slow
	if err != nil && anywhere {
		if real, wrong := within(folder, folder); wrong == nil {
			found, err, elsewhere = real, nil, true
		}
	}
	if err != nil {
		return err
	}
	h.c.mu.Lock()
	defer h.c.mu.Unlock()
	if err := h.ctx.Err(); err != nil {
		return err
	}
	if h.a.project != found {
		h.a.project = found
		h.c.log("%s works in %s now", h.a.called(), settings.Show(found))
		h.c.tell()
	}
	if elsewhere { // the next agent starts in the folder of its product
		return nil
	}
	if err := h.c.projects.set(h.a.product.ID, found); err != nil {
		h.c.log("The list of projects couldn't be saved: %v", err)
	}
	return nil
}

func (h host) Log(format string, values ...any) {
	h.c.log("%s: %s", h.a.called(), fmt.Sprintf(format, values...))
}

func (h host) Running(session string) {
	h.c.mu.Lock()
	defer h.c.mu.Unlock()
	if h.ctx.Err() != nil {
		return
	}
	h.a.session = session
	if h.c.doing[h.a.kind.ID].state != "" && h.c.stateOf(h.a.kind.ID) != protocol.AtLimit { // so it could start
		h.c.is(h.a.kind.ID, doing{})
	}
	if h.a.back != nil {
		close(h.a.back)
		h.a.back, h.a.due = nil, false
		h.c.log("Restarted %s", h.a.about())
		h.c.tell()
		h.c.applyIfSafe(h.a)
	}
	if h.a.state != protocol.Starting {
		return
	}
	h.a.state = protocol.Running
	h.c.saveFor(h.a, h.a.told())
	h.c.sendFor(h.a, protocol.Agent(h.a.told()))
	h.c.log("Started %s", h.a.about())
	h.c.tell()
}

func (h host) Working(working bool) {
	h.c.mu.Lock()
	defer h.c.mu.Unlock()
	if h.a.working != working {
		h.a.working = working
		h.c.tell()
	}
	h.c.applyIfSafe(h.a)
}

func (h host) Left(runs bool) {
	h.c.mu.Lock()
	defer h.c.mu.Unlock()
	if h.a.left != runs {
		h.a.left = runs
		h.c.tell()
	}
	h.c.applyIfSafe(h.a)
}

func (h host) May() settings.Settings {
	h.c.mu.Lock()
	defer h.c.mu.Unlock()
	return h.c.may(h.a)
}

func (h host) Page(open func() error) {
	h.c.mu.Lock()
	defer h.c.mu.Unlock()
	before := h.a.page != nil
	h.a.page = open
	if before != (open != nil) {
		h.c.tell()
	}
}

// Refused takes a free place. When there is none, the name is only in the log, and "outpost websites --add" adds it. That of an agent of someone else also is:
// nobody should open a website for all agents because somebody else wanted it.
func (h host) Refused(website string) {
	if entry, err := filter.Entry(website); err != nil || entry != website || strings.Contains(website, "*") || len(website) > longestWebsite {
		return
	}
	h.c.mu.Lock()
	defer h.c.mu.Unlock()
	free := -1
	for i, r := range h.c.refused {
		if r.name == website {
			return
		}
		if free < 0 && (r.by == nil || filter.On(h.c.settings.Websites, r.name)) {
			free = i
		}
	}
	if free < 0 || h.ctx.Err() != nil || h.a.by != "" {
		return
	}
	h.c.refused[free] = refusal{website, h.a}
	h.c.tell()
}

func (h host) Ask(ctx context.Context, permission protocol.Asked, exact, folder string, why ...protocol.Why) (agents.Answer, error) {
	if len(why) == 0 { // it is only asked when that is set to Ask
		why = []protocol.Why{{Permission: permission}}
	}
	return h.ask(ctx, permission, nil, false, exact, folder, why)
}

func (h host) AskAddress(ctx context.Context, permission protocol.Asked, exact, folder string) (agents.Answer, error) {
	// No permission is why it is asked, and the exact text says what it is about
	return h.ask(ctx, permission, nil, true, exact, folder, []protocol.Why{})
}

func (h host) AskLogins(ctx context.Context, names []string, exact, folder string, why ...protocol.Why) (agents.Answer, error) {
	h.c.mu.Lock()
	closed, speaks := h.c.loginsClosed(h.a), h.c.speaksFor(h.a)
	h.c.mu.Unlock()
	if closed && h.a.by == "" {
		return agents.Answer{}, agents.ErrLoginsClosed
	}
	if speaks != 0 && speaks < protocol.Sharing {
		return agents.Answer{}, agents.ErrCantAsk
	}
	return h.ask(ctx, protocol.AskedDeploy, names, true, exact, folder, why)
}

// loginsClosed says that an answer of CloudReady opens no logins. What the agent started with counts, unless it is stricter now.
func (c *Control) loginsClosed(a *agent) bool {
	return a.settings.ChatLogins == protocol.Never || c.settings.ChatLogins == protocol.Never
}

// afterNo is how long a question without a yes keeps its place. All others of this connection wait behind what one agent asks.
const afterNo = time.Minute

// ask has names when the question is about these logins, and not about those that are open for deploying. With `runner`, who runs the computer always answers.
func (h host) ask(ctx context.Context, permission protocol.Asked, names []string, runner bool, exact, folder string, why []protocol.Why) (said agents.Answer, err error) {
	var none agents.Answer
	if len([]rune(exact)) > protocol.MaxExact {
		return none, agents.ErrTooLong
	}
	// What is too much for CloudReady would hold up all else that this computer has to say
	select {
	case h.a.places <- struct{}{}:
		defer func() {
			free := func() { <-h.a.places }
			if err == nil && !said.Allow || ctx.Err() != nil { // a command can ask in a loop, and take each question back or not care about the no
				time.AfterFunc(afterNo, free)
			} else {
				free()
			}
		}()
	case <-ctx.Done():
		return none, ctx.Err()
	case <-h.ctx.Done():
		return none, h.ctx.Err()
	}
	for {
		said, again, err := h.askOnce(ctx, permission, names, runner, exact, folder, fitting(why, exact))
		if !again {
			return said, err
		}
	}
}

// askOnce is one question. It has to be asked `again` when somebody else is to be asked by now.
func (h host) askOnce(ctx context.Context, permission protocol.Asked, names []string, runner bool, exact, folder string, why []protocol.Why) (said agents.Answer, again bool, err error) {
	q := &request{
		message: protocol.AskPerson{
			Request: "request_" + strings.ToLower(rand.Text()), Start: h.a.start, Permission: permission, Exact: exact, Folder: settings.Show(folder), Logins: []string{}, Why: why, Agent: h.as.ID,
		},
		answer: make(chan agents.Answer, 1), over: make(chan error, 1), logins: names, runner: runner,
	}
	h.c.mu.Lock()
	if err := h.ctx.Err(); err != nil {
		h.c.mu.Unlock()
		return said, false, err
	}
	if h.c.neverMay(h.a, q) {
		h.c.mu.Unlock()
		return said, false, agents.ErrNotAllowed
	}
	q.message.To = h.c.asksWho(h.a, q)
	if permission == protocol.AskedDeploy && h.a.settings.ChatLogins != protocol.Never { // otherwise an answer from there opens none
		q.message.Logins = settings.Kinds(h.a.logins)
	}
	if names != nil {
		if q.message.Logins = names; h.c.loginsClosed(h.a) {
			q.message.Logins = []string{}
		}
	}
	if _, err := protocol.Write(q.message, protocol.Version); err != nil {
		h.c.mu.Unlock()
		return said, false, err
	}
	h.a.asks = append(h.a.asks, q)
	h.c.sendFor(h.a, q.message)
	of := string(permission)
	if names != nil {
		of += " with the login for " + strings.Join(names, " and ")
	}
	h.c.log("Asked for %s, as %s (%s): %s", h.a.who(), q.message.Request, of, exact)
	h.c.tell()
	h.c.mu.Unlock()
	if q.message.To == protocol.ToRunner {
		asking, over := context.WithCancel(ctx)
		defer over() // takes the question away, wherever it was answered
		defer context.AfterFunc(h.ctx, over)()
		go h.c.askRunner(asking, h.a, q)
	}

	select {
	case said := <-q.answer:
		return said, false, nil
	case err := <-q.over:
		return said, err == nil, err
	case <-ctx.Done():
		err = ctx.Err()
	case <-h.ctx.Done():
		err = h.ctx.Err()
	}
	h.c.mu.Lock()
	defer h.c.mu.Unlock()
	if i := slices.Index(h.a.asks, q); i >= 0 {
		h.a.asks = slices.Delete(h.a.asks, i, i+1)
		h.c.applyIfSafe(h.a)
		h.c.sendFor(h.a, protocol.Withdraw{Request: q.message.Request})
		h.c.tell()
	}
	return said, false, err
}

func (h host) Choose(ctx context.Context) (protocol.Choice, error) {
	select {
	case h.a.places <- struct{}{}:
		defer func() { <-h.a.places }()
	case <-ctx.Done():
		return "", ctx.Err()
	case <-h.ctx.Done():
		return "", h.ctx.Err()
	}
	choice := make(chan protocol.Choice, 1)
	n := h.need(protocol.Safeguard, choice)
	h.c.mu.Lock()
	if err := h.ctx.Err(); err != nil {
		h.c.mu.Unlock()
		return "", err
	}
	if h.c.speaksFor(h.a) != 0 && h.c.speaksFor(h.a) < protocol.Needing {
		h.c.mu.Unlock()
		return "", agents.ErrCantAsk
	}
	h.c.raise(h.a, n)
	h.c.mu.Unlock()

	err := agents.ErrCantAsk
	select {
	case chosen, ok := <-choice:
		if ok {
			return chosen, nil
		}
	case <-ctx.Done():
		err = ctx.Err()
	case <-h.ctx.Done():
		err = h.ctx.Err()
	}
	h.c.mu.Lock()
	defer h.c.mu.Unlock()
	h.c.drop(h.a, n)
	return "", err
}

func (h host) Needs(kind protocol.Need, resets time.Time, says ...string) (over func()) {
	n := h.need(kind, nil)
	n.message.Says = protocol.OneLine(strings.Join(says, " "), protocol.MaxSays)
	if !resets.IsZero() && kind == protocol.UsageLimit {
		n.message.Resets = moment(resets)
	}
	h.c.mu.Lock()
	defer h.c.mu.Unlock()
	if h.ctx.Err() == nil {
		h.c.raise(h.a, n)
		if kind == protocol.UsageLimit {
			h.c.limited(h.a.kind.ID, resets)
		}
	}
	return func() {
		h.c.mu.Lock()
		defer h.c.mu.Unlock()
		if slices.Contains(h.a.needs, n) && kind == protocol.UsageLimit && h.ctx.Err() == nil { // it goes on. One that was only stopped says nothing about the limit
			h.c.is(h.a.kind.ID, doing{})
		}
		h.c.drop(h.a, n)
	}
}

func (h host) need(kind protocol.Need, choice chan protocol.Choice) *need {
	return &need{protocol.Needs{Request: "request_" + strings.ToLower(rand.Text()), Start: h.a.start, Kind: kind}, choice}
}

func (h host) NewKey(ctx context.Context) (string, error) {
	h.c.mu.Lock()
	if h.a.newKey == nil {
		h.a.newKey = make(chan struct{})
		h.c.sendFor(h.a, protocol.NewKey{Start: h.a.start})
	}
	came := h.a.newKey
	h.c.mu.Unlock()
	select {
	case <-came:
	case <-ctx.Done():
		return "", ctx.Err()
	case <-h.ctx.Done():
		return "", h.ctx.Err()
	}
	h.c.mu.Lock()
	defer h.c.mu.Unlock()
	return h.c.address(h.a), nil
}

func (h host) Reconnected() <-chan struct{} {
	h.c.mu.Lock()
	defer h.c.mu.Unlock()
	h.a.watchedReconnect = true
	return h.a.reconnected
}

func (h host) Interrupted() <-chan struct{} { return h.a.interrupted }

func (h host) Notified() <-chan struct{} { return h.a.notified }

func (h host) Wake() {
	h.c.mu.Lock()
	defer h.c.mu.Unlock()
	if h.c.speaksFor(h.a) >= protocol.Waking {
		h.c.sendFor(h.a, protocol.Wake{Start: h.a.start})
	}
}

// signal leaves something in a channel with room for one. When there is something already, nobody has looked at it yet.
func signal(in chan<- struct{}) {
	select {
	case in <- struct{}{}:
	default:
	}
}
