package control

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/ask"
	"github.com/oknormal/cloudready-outpost/internal/known"
	"github.com/oknormal/cloudready-outpost/internal/link"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
	"github.com/oknormal/cloudready-outpost/internal/terminals"
)

// mounting is how long after the start of Outpost a disk can still come.
const mounting = 5 * time.Minute

// begin is a Start: from here on it is decided on this computer what happens.
func (c *Control) begin(scope *productLink, m protocol.Start) {
	if c.ending {
		return // CloudReady says it again when Outpost is back
	}
	if scope != nil && (!scope.current() || m.Product.ID != scope.id() || m.By.ID == "" ||
		m.By.Name == "" || m.By.ID == scope.runner || m.Own || m.Takes != "") {
		c.log("Refused a start outside the product connection's scope")
		return
	}
	out, starts := c.connectionState(scope)
	if a := c.findOn(scope, m.Start); a != nil {
		if a.state == protocol.Waiting {
			a.take(m.Key, m.Lasts)
			c.prompt(a, m)
		}
		out.Put(protocol.Agent(a.told()))
		return
	}
	if known := starts.find(m.Start); known != nil {
		out.Put(protocol.Agent(known.AgentState))
		return
	}
	if scope == nil {
		if pending := c.productLinks[m.Product.ID]; pending != nil && pending.handingOff() &&
			!slices.Contains(c.settings.Leaving, m.Product.ID) {
			pending.upgrade.hold(m)
			return
		}
	}
	c.suits()
	// Whose agent it is goes by who runs this computer, and not by what the message calls it. A CloudReady before Sharing only has agents of that person
	own := scope == nil && (m.By.ID == "" || m.By.ID == c.settings.Runner || c.settings.Runner == "" && m.By.ID == c.runner)
	agree, by, whose := own == m.Own, "", ""
	if !own || !agree {
		by, whose, m.Chat, m.Name = m.By.Name, m.By.ID, "", ""
	}
	who, about := theAgent(by, whose, m.Start, m.Chat), ""
	if m.Takes != "" {
		about = ", to take over from an agent in a terminal"
		delete(c.migrating, m.Takes) // that is what came of it. When it fails, the person can press it again
	}
	signal(c.relook)
	c.log("CloudReady asked for %s about %s%s", who, m.Product.Name, about)
	kind, cant := c.kindFor(m.Agent, by, whose)
	if kind.ID != protocol.ClaudeCode {
		who += " (" + kind.ID + ")"
	}
	var permission protocol.Asked
	refuse := func(reason protocol.Reason, why string) {
		c.log("Didn't start %s: %s", who, why)
		state := protocol.AgentState{Start: m.Start, State: protocol.Failed, Reason: reason, Agent: kind.ID, Permission: permission}
		c.saved(starts.set(m.Product.ID, state))
		out.Put(protocol.Agent(state))
	}
	if !agree {
		refuse(protocol.NotShared, "CloudReady and this computer don't agree about who runs it. Log out and in again")
		return
	}
	folder, only, failure := c.place(scope, m.Product, by)
	if failure == nil && cant != nil {
		failure, permission = cant, cant.Permission
	}
	project, takes := folder, (*terminals.Terminal)(nil)
	if failure == nil && m.Takes != "" {
		for _, t := range c.movable() {
			if t.Hash == m.Takes {
				project, takes = takesOverIn(folder, t.Folder), &t
			}
		}
	}
	switch {
	case failure != nil:
		refuse(failure.Reason, failure.Err.Error())
		return
	case m.Takes != "" && takes == nil:
		refuse(protocol.Other, "the agent in a terminal that it should take over from isn't here")
		return
	case slices.ContainsFunc(c.live, func(a *agent) bool { return a.scope == scope && by == "" && a.by == "" && a.chat == m.Chat }):
		refuse(protocol.Other, "it has one already")
		return
	case c.count() >= c.settings.AgentLimit:
		if !slices.Contains(c.full, scope) {
			c.full = append(c.full, scope)
		}
		refuse(protocol.TooMany, fmt.Sprintf("there are %d already", c.count()))
		return
	}
	c.lost = slices.DeleteFunc(c.lost, func(l Lost) bool { return by == "" && l.Chat == m.Chat })
	a := &agent{
		scope: scope, policy: m.Policy, role: m.Role, start: m.Start, chat: m.Chat, name: m.Name, kind: kind, by: by, whose: whose, product: m.Product, folder: folder, only: only, project: project, takes: takes, settings: c.settingsFor(scope, by, whose),
		state: protocol.Starting, since: time.Now(), decided: make(chan bool, 1), gone: make(chan struct{}),
		reconnected: make(chan struct{}), interrupted: make(chan struct{}, 1), notified: make(chan struct{}, 1), places: make(chan struct{}, protocol.MaxAsks-needKinds),
	}
	if a.role == "" {
		a.role = protocol.ChatRole
	}
	c.prompt(a, m)
	if a.settings.Permissions.NewChat != protocol.Allow {
		a.state = protocol.Waiting
	}
	a.take(m.Key, m.Lasts)
	a.ctx, a.stop = context.WithCancel(context.Background())
	// Before anything starts: otherwise the same start could come again after a crash, and start a second agent.
	if err := starts.set(a.product.ID, a.told()); err != nil {
		a.stop()
		refuse(protocol.Other, fmt.Sprintf("it can't be remembered: %v", err))
		return
	}
	c.live = append(c.live, a)
	out.Put(protocol.Agent(a.told()))
	c.tell()
	c.working.Go(func() { c.run(a) })
}

// suits reads the settings, so that a change by hand counts too.
func (c *Control) suits() {
	c.read()
	c.tell()
}

// place gives the folder of the agents of a product, and whether it is only for that. Without a failure, an agent can start there: for the runner, or with
// `by` for someone else. Call suits before it.
func (c *Control) place(scope *productLink, product protocol.Product, by string) (string, bool, *agents.Failure) {
	if c.broken != nil {
		return "", false, &agents.Failure{Reason: protocol.Other, Err: errors.New("the settings are broken")}
	}
	if slices.Contains(c.settings.Leaving, product.ID) {
		return "", false, &agents.Failure{Reason: protocol.NotShared, Err: errors.New("the operator disconnected this product")}
	}
	if scope == nil && c.activeProduct(product.ID) {
		return "", false, &agents.Failure{Reason: protocol.NotShared, Err: errors.New("the product has a scoped connection")}
	}
	if by != "" {
		if err := c.sharedFor(scope, product.ID); err != nil {
			return "", false, &agents.Failure{Reason: protocol.NotShared, Err: err}
		}
	}
	folder, only := c.folderOf(product.ID)
	if folder == "" {
		return "", false, &agents.Failure{Reason: protocol.NoFolder,
			Err: fmt.Errorf("no folder is chosen for %s on this computer. Run \"outpost connect\"", product.Name)}
	}
	if err := c.halfMoved(folder); err != nil {
		return "", false, &agents.Failure{Reason: protocol.Other, Err: err}
	}
	if err := c.leads(product.ID, folder); err != nil && !errors.Is(err, fs.ErrNotExist) { // see there for one that is gone
		return "", false, &agents.Failure{Reason: protocol.FolderGone, Err: err}
	}
	return folder, only, nil
}

// run is the life of an agent, from the approval to the end.
func (c *Control) run(a *agent) {
	defer close(a.gone)
	defer a.stop()
	state, reason, permission := protocol.Stopped, protocol.Reason(""), protocol.Asked("")
	err := c.still(a, false)
	if err == nil {
		err = c.approved(a)
	}
	for err == nil {
		if err = c.still(a, true); err != nil {
			break
		}
		if err = c.work(a); c.restarted(a) {
			err = nil
			continue
		}
		if err == nil {
			err = &agents.Failure{Reason: protocol.Crashed, Err: errors.New("it ended by itself")}
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	var failure *agents.Failure
	switch {
	case a.ctx.Err() != nil:
		if a.cut {
			state = protocol.CutOff
		}
		c.log("Stopped %s", a.about())
	case errors.Is(err, errDeclined):
		state = protocol.Declined
		c.log("Declined on this computer: %s", a.about())
	default:
		state, reason = protocol.Failed, protocol.Other
		if errors.As(err, &failure) {
			reason, permission = failure.Reason, failure.Permission
			c.came(a, failure)
		}
		c.log("Failed: %s. %v", a.about(), err)
		if a.due && a.back != nil {
			c.lose(a, reason)
		}
	}
	for _, q := range a.asks {
		c.sendFor(a, protocol.Withdraw{Request: q.message.Request})
	}
	a.asks = nil
	for _, n := range slices.Clone(a.needs) {
		c.drop(a, n)
	}
	if a.watchedReconnect {
		switch {
		case a.scope == nil && c.status.State != link.Connected:
			c.endedBack[nil] = append(c.endedBack[nil], a.reconnected)
		case a.scope != nil && a.scope.current() && a.scope.status.State != link.Connected:
			c.endedBack[a.scope] = append(c.endedBack[a.scope], a.reconnected)
		}
	}
	if c.speaksFor(a) >= protocol.Preferences && a.runtime != nil && (a.runtime.State == "verified" || a.runtime.State == "waiting" || a.runtime.State == "paused") {
		m := *a.runtime
		m.State = "ended"
		m.Detail = "This agent has ended"
		c.sendFor(a, m)
	}
	c.forgetMemory(a)
	c.live = slices.DeleteFunc(c.live, func(one *agent) bool { return one == a })
	for i, r := range c.refused {
		if r.by == a {
			c.refused[i] = refusal{}
		}
	}
	last := protocol.AgentState{Start: a.start, State: state, Reason: reason, Agent: a.kind.ID, Permission: permission}
	c.saveFor(a, last)
	message := protocol.Agent(last)
	if _, err := protocol.Write(message, protocol.Version); err != nil { // a reason that a Runner made up
		c.log("%v", err)
		last.Reason, last.Permission = protocol.Other, ""
		c.saveFor(a, last)
		message = protocol.Agent(last)
	}
	c.sendFor(a, message)
	c.tellRoom()
	c.tell()
}

var errDeclined = errors.New("the person said no")

// approved waits for the person when new chats are set to Ask. Only a yes goes on.
func (c *Control) approved(a *agent) error {
	if err := c.arrives(a); err != nil {
		return err
	}
	if a.settings.Permissions.NewChat == protocol.Allow {
		return nil
	}
	c.log("Waiting to be approved on this computer: %s", a.about())
	c.mu.Lock()
	question := Agent{By: a.by, Called: c.calls(a), Product: a.product.Name, Folder: settings.Show(a.project), Takes: a.takes != nil}.Question()
	question.ID = a.localID()
	c.mu.Unlock()
	asking, answered := context.WithCancel(a.ctx)
	defer answered() // takes the question away when it was answered in another place
	show := func(ctx context.Context, q ask.Question, answered func(yes bool)) { c.once(ctx, q, answered) }
	if a.by != "" {
		show = c.onScreen
	}
	go show(asking, question, func(yes bool) {
		c.mu.Lock()
		defer c.mu.Unlock()
		if a.ctx.Err() == nil {
			a.decide(yes)
		}
	})
	select {
	case <-a.ctx.Done():
		return a.ctx.Err()
	case yes := <-a.decided:
		if !yes {
			return errDeclined
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	// The person can have changed something while the chat waited. That counts, because the agent only starts now.
	if err := c.placed(a); err != nil {
		return err
	}
	if c.speaksFor(a) >= protocol.Preferences {
		// The start snapshot predates local approval. The provider's first
		// refresh must obtain the current saved policy before launching.
		a.policyRead = true
	}
	a.state = protocol.Starting
	c.saveFor(a, a.told())
	c.sendFor(a, protocol.Agent(a.told()))
	c.tell()
	return nil
}

// Question is what the person is asked before this one starts, when new chats are set to Ask.
func (a Agent) Question() ask.Question {
	q := ask.Question{Title: "Start an agent for a new chat?", Text: fmt.Sprintf("%s, in %s", a.Product, a.Folder), Yes: "Start", No: "Not now"}
	if a.By != "" && a.Called == "" {
		q.Title = fmt.Sprintf("Start an agent for %s?", a.By)
	}
	if a.Takes {
		q.Title, q.Yes = "Take over the agent in a terminal?", "Take over"
		q.Text += "\nThe one in the terminal ends when the new one is ready."
	}
	return q
}

// once shows a question until it is answered, here or in another place. When it is closed, it still waits in the window of Outpost. The error says that the
// desktop can't show it.
func (c *Control) once(ctx context.Context, q ask.Question, answered func(yes bool)) (cant error) {
	shown, closeIt := context.WithCancel(ctx)
	over := make(chan struct{})
	go func() {
		defer close(over)
		q.Listed = true // see view.Agent.Questions
		answer, err := c.config.Desktop.Ask(shown, q)
		if err != nil && shown.Err() == nil {
			c.log("The question can't be shown on the desktop: %v. Run \"outpost approve\" to answer it", err)
			cant = err
		}
		if err == nil && answer != ask.None {
			answered(answer == ask.Yes)
		}
	}()
	select {
	case <-ctx.Done():
	case <-over:
	}
	closeIt()
	<-over
	return cant
}

func there(folder string) error {
	if info, err := os.Stat(folder); err != nil || !info.IsDir() {
		return &agents.Failure{Reason: protocol.FolderGone, Err: fmt.Errorf("%s isn't there any more", settings.Show(folder))}
	}
	return nil
}

// arrives is there for an agent that comes back after the computer was started: its disk can be mounted later than Outpost starts.
func (c *Control) arrives(a *agent) error {
	err := there(a.folder)
	if err == nil {
		return nil
	}
	c.mu.Lock()
	_, starts := c.connectionState(a.scope)
	before := slices.ContainsFunc(starts.all, func(s start) bool { return s.Product == a.product.ID && s.State == protocol.CutOff })
	c.mu.Unlock()
	if left := mounting - time.Since(c.began); before && left > 0 {
		c.log("Waiting for the folder of %s: %v", a.about(), err)
		for over := time.After(left); err != nil; err = there(a.folder) {
			select {
			case <-a.ctx.Done():
				return a.ctx.Err()
			case <-over:
				return err
			case <-time.After(2 * time.Second):
			}
		}
	}
	return err
}

// work runs the program of an agent.
func (c *Control) work(a *agent) error {
	c.mu.Lock()
	again := a.anew
	a.anew = false
	if again { // everything is as for one that starts now
		if err := c.placed(a); err != nil {
			c.mu.Unlock()
			return err
		}
	}
	ctx, end := context.WithCancel(a.ctx)
	defer end()
	a.end = end
	h := host{c: c, a: a, ctx: ctx}
	c.mu.Unlock()
	if err := c.room(ctx, a); err != nil {
		return err
	}
	if err := c.ready(ctx, a); err != nil {
		return err
	}
	c.mu.Lock()
	address, left := c.address(a), time.Until(a.until)
	c.mu.Unlock()
	if left < soon || again { // it was approved late, or its key is used up
		var err error
		if address, err = h.NewKey(ctx); err != nil {
			return err
		}
	}
	if err := there(a.folder); err != nil {
		return err
	}
	c.mu.Lock() // the folders can have changed by now
	moved, shared := c.leads(a.product.ID, a.folder), error(nil)
	if a.by != "" {
		shared = c.sharedFor(a.scope, a.product.ID)
	}
	c.mu.Unlock()
	if shared != nil {
		return &agents.Failure{Reason: protocol.NotShared, Err: shared}
	}
	if moved != nil {
		return &agents.Failure{Reason: protocol.FolderGone, Err: moved}
	}
	c.mu.Lock()
	at, worked := a.project, a.session != ""
	c.mu.Unlock()
	project, gone := within(a.folder, at)
	switch {
	case worked && gone == nil: // it goes on where it was, and not where another agent of the product went
	case a.takes == nil:
		project = c.startsIn(ctx, a.folder, a.product)
	default:
		project = takesOverIn(a.folder, a.takes.Folder) // again, because the folders can have changed by now
	}
	c.mu.Lock()
	a.project = project
	job := agents.Job{
		Start: a.start, Kind: a.kind, By: a.by, Product: a.product, Name: a.name, Address: address, Folder: a.folder, Only: a.only, Project: project, Settings: a.settings,
		Sandbox: c.sandbox(a.settings), Resume: a.session, Browser: a.browser, Protect: known.Runs(c.kinds),
		Policy: a.policy, Role: a.role, Request: a.policyRequest,
		NewRun: h.nextRun, Report: h.runtime, Refresh: h.refreshPolicy, Models: h.models,
	}
	job.Settings.Prompt = a.prompt // the one that it started with, also after a restart
	c.tell()
	c.mu.Unlock()
	job = c.config.withLogins(job, a.about(), c.log)
	c.mu.Lock()
	a.logins = job.Logins
	c.mu.Unlock()
	c.log("Starting %s", a.about())
	err := c.config.Runner.Run(ctx, job, h)
	if err != nil && ctx.Err() == nil {
		c.mu.Lock()
		if c.speaksFor(a) >= protocol.Preferences && a.runtime != nil && a.runtime.State == "waiting" {
			r := *a.runtime
			r.State = "failed"
			r.Detail = "The client could not verify this launch; update the client or choose another model"
			a.runtime = &r
			c.sendFor(a, r)
		}
		c.mu.Unlock()
	}
	return err
}

func (c *Control) address(a *agent) string { return a.settings.Server + "/mcp/" + a.key }

// end is a Stop.
func (c *Control) end(scope *productLink, start string) {
	if a := c.findOn(scope, start); a != nil {
		c.log("CloudReady asked to stop %s", a.about())
		a.stop() // it says so when it has stopped
		return
	}
	state := protocol.AgentState{Start: start, State: protocol.Stopped, Agent: protocol.ClaudeCode} // nobody knows which it was
	out, starts := c.connectionState(scope)
	if known := starts.find(start); known != nil {
		state = known.AgentState
	}
	out.Put(protocol.Agent(state))
}

// still waits until no projects are moved, and looks again where the agent works then. With `enters`, no project moves away from it after that.
func (c *Control) still(a *agent, enters bool) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	for c.moving != nil {
		over := c.moving
		c.mu.Unlock()
		select {
		case <-a.ctx.Done():
		case <-over:
		}
		c.mu.Lock()
		if err := a.ctx.Err(); err != nil {
			return err
		}
		if err := c.placed(a); err != nil {
			return err
		}
	}
	a.inside = a.inside || enters
	return nil
}

// placed gives an agent its folder as it is now.
func (c *Control) placed(a *agent) error {
	c.suits()
	folder, only, failure := c.place(a.scope, a.product, a.by)
	if failure != nil {
		return failure
	}
	kind, failure := c.kindFor(a.kind.ID, a.by, a.whose)
	if failure != nil {
		return failure
	}
	a.kind = kind
	if a.session == "" { // one that is started again stays where it works, see work
		a.project = folder
		if a.takes != nil {
			a.project = takesOverIn(folder, a.takes.Folder)
		}
	}
	a.folder, a.only, a.settings = folder, only, c.settingsFor(a.scope, a.by, a.whose)
	return nil
}
