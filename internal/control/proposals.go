package control

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/ask"
	"github.com/oknormal/cloudready-outpost/internal/filter"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
	"github.com/oknormal/cloudready-outpost/internal/update"
)

// An agent of the person can look at the settings and propose others. Nobody else's can: what is allowed here, and which websites, is only for who runs this
// computer. A proposal is a question at this computer, in the words of Outpost: nothing that the agent wrote is in it but the names of websites. Only a press
// there changes something, and then exactly what was shown.

// Proposal is one that waits for the person at this computer.
type Proposal struct {
	ID    string    `json:"id"`
	Lines []string  `json:"lines"` // what would be different, with what is now
	Means string    `json:"means"` // what else there is to know
	Since time.Time `json:"since"`
}

// About is what stands next to the lines. where is the chat of the agent, such as "this chat".
func (p Proposal) About(where string) string {
	return fmt.Sprintf("Your agent in %s asks for it. %sPress %s only if you asked for it.", where, p.Means, changeIt)
}

const changeIt = "Change"

// Question is what the person reads. Each line has a mark, as a command has.
func (p Proposal) Question(where string) ask.Question {
	return ask.Question{ID: p.ID, Title: "Change settings of Outpost?", Text: p.About(where) + "\n" + ask.Visible(p.Exact()), Exact: true, Yes: changeIt, No: "Don’t change"}
}

// Exact are all lines.
func (p Proposal) Exact() string { return strings.Join(p.Lines, "\n") }

// proposes is the start of each id. No other question has one like that, and nobody can guess the rest, so a press for something else never answers it.
const proposes = "proposal_"

// IsProposal says whether a question is about one.
func IsProposal(id string) bool { return strings.HasPrefix(id, proposes) }

// proposal is a Proposal and what comes of it. An agent has one at a time.
type proposal struct {
	Proposal
	wants  []settings.Wanted
	taken  bool               // somebody answered it, and it is being done
	waits  int                // how many calls of the agent wait for it
	said   string             // what came of it
	over   chan struct{}      // closes when said is there
	unseen chan struct{}      // gets something when nothing here could show it
	close  context.CancelFunc // takes the question off the screen
}

const (
	saidNo        = "The person said no, so nothing changed. Don't propose it again and don't look for another way, unless they bring it up."
	saidMeanwhile = "The settings were changed while the person was asked, so the question was taken away and changed nothing. Look at settings again."
	// After a no, an agent can't propose for so long, and for twice as long after the next one.
	quiet     = time.Minute
	mostQuiet = time.Hour
	// mostWebsites can be in one question, so that the person reads each.
	mostWebsites = 4
)

var (
	errNotNow    = errors.New("The settings of Outpost can't be changed now")
	errMeanwhile = errors.New("the settings are other ones than those that were shown")
)

// propose checks what an agent wants and writes the question, as the settings are. shared says that agents of others can run here. It is asked again before
// anything is changed: when the question would be another one by then, nobody said yes to it.
func (config Config) propose(wants []settings.Wanted, s settings.Settings, shared bool) (p Proposal, err error) {
	website := func(w settings.Wanted) bool {
		return w.Setting == settings.AddsWebsite || w.Setting == settings.RemovesWebsite
	}
	if len(wants) == 0 || len(wants) > mostWebsites || len(wants) > 1 && !all(wants, website) {
		return p, fmt.Errorf("Propose one setting at a time, or up to %d websites", mostWebsites)
	}
	after := s
	more, means := false, []string{}
	for _, w := range wants {
		if err := w.Theirs(); err != nil {
			return p, err
		}
		if err := after.Make([]settings.Wanted{w}, config.sandbox); err != nil {
			return p, errors.New(strings.TrimPrefix(err.Error(), "--"))
		}
		if w.Is(s) {
			if website(w) {
				return p, fmt.Errorf("Nothing to change: %s is on the list already", w.Value)
			}
			return p, fmt.Errorf("Nothing to change: %s is %s already", w.Setting, w.Value)
		}
		if err := config.held(w, s); err != nil {
			return p, fmt.Errorf("Nobody was asked: %w", err)
		}
		p.Lines = append(p.Lines, w.Line(s))
		more = more || w.More(s)
		if text := w.Means(s); text != "" && !slices.Contains(means, text) {
			means = append(means, text)
		}
	}
	if more {
		means = slices.Insert(means, 0, "Agents can do more after this.")
	}
	switch {
	case wants[0].Setting == settings.TheLimit || wants[0].Setting == settings.TheUpdates: // it says so
	case shared && !reflect.DeepEqual(forOthers(s), forOthers(after)):
		means = append(means, "It counts for all agents on this computer, also those of others.")
	default:
		means = append(means, "It counts for all your agents on this computer.")
	}
	for _, one := range means {
		p.Means += one + " "
	}
	if !ask.Fits(ask.Visible(p.Exact())) {
		return p, errors.New("This is too much for one question. Propose fewer at once")
	}
	return p, nil
}

// forOthers matches what Settings.For enforces plus the browser rule in agents.Job.Browses.
func forOthers(s settings.Settings) settings.Settings {
	s = s.For("")
	if s.Browser.Preferred == settings.Debugger {
		s.Browser.Preferred = settings.Headless
	}
	return s
}

// withOthers needs the lock.
func (c *Control) withOthers(s settings.Settings) bool {
	return State{Settings: s, Legacy: c.legacy, Connections: c.productAccesses()}.Shared()
}

func (h host) Propose(wants []settings.Wanted) (string, error) {
	c, a := h.c, h.a
	c.mu.Lock()
	defer c.mu.Unlock()
	switch {
	case !h.seesSettings():
		return "", errNoSettings
	case h.ctx.Err() != nil || c.ending || c.broken != nil:
		return "", errNotNow
	case a.proposes != nil:
		return "", fmt.Errorf("The person hasn't answered what you proposed before. Wait for that first, with only wait: %q", a.proposes.ID)
	case time.Now().Before(a.noUntil):
		return "", errors.New("The person said no a short time ago, so Outpost doesn't ask them again yet. They can change it themselves in the window of Outpost")
	}
	var rest []settings.Wanted // without what is so already, when something else is left
	for _, w := range wants {
		if w.Setting == settings.AddsWebsite || w.Setting == settings.RemovesWebsite {
			entry, err := filter.Entry(w.Value) // as it is on the list, so that the question has that
			if err != nil {
				return "", err
			}
			w.Value = entry
		}
		if w.Setting == settings.TheUpdates && (c.update.Kind == "" || c.update.Kind == update.Cannot) {
			return "", errors.New("Nobody was asked: this Outpost can't update itself")
		}
		if !slices.Contains(rest, w) && (len(wants) == 1 || !w.Is(c.settings)) {
			rest = append(rest, w)
		}
	}
	if len(rest) == 0 && len(wants) > 1 {
		return "", errors.New("Nothing to change: all of it is so already")
	}
	wants = rest
	shown, err := c.config.propose(wants, c.settings, c.withOthers(c.settings))
	if err != nil {
		return "", err
	}
	shown.ID, shown.Since = proposes+strings.ToLower(rand.Text()), time.Now()
	ctx, closeIt := context.WithCancel(a.ctx)
	p := &proposal{Proposal: shown, wants: wants, over: make(chan struct{}), unseen: make(chan struct{}, 1), close: closeIt}
	a.proposes, a.came = p, nil
	c.log("%s proposes to change the settings: %s", a.called(), words(wants))
	c.tell()
	where := "its chat"
	if a.name != "" {
		where = "“" + protocol.OneLine(a.name, 60) + "”"
	}
	go c.showProposal(ctx, p, shown.Question(where))
	return p.ID, nil
}

func all(wants []settings.Wanted, is func(settings.Wanted) bool) bool {
	return !slices.ContainsFunc(wants, func(w settings.Wanted) bool { return !is(w) })
}

func words(wants []settings.Wanted) string {
	all := make([]string, len(wants))
	for i, w := range wants {
		all[i] = w.String()
	}
	return strings.Join(all, " ")
}

// showProposal puts it on the desktop until it is over. There is one of these at a time, as in askRunner. It also waits in the window.
func (c *Control) showProposal(ctx context.Context, p *proposal, q ask.Question) {
	select {
	case c.screen <- struct{}{}:
	case <-ctx.Done():
		return
	}
	defer func() { <-c.screen }()
	err := c.once(ctx, q, func(yes bool) {
		if _, err := c.AnswerProposal(p.ID, yes, "on the desktop"); err != nil {
			c.log("The settings weren't changed: %v", err)
		}
	})
	if err != nil {
		signal(p.unseen)
	}
}

// AnswerProposal is what the person at this computer said. It says whether that one still waited: the first answer counts. The error is why a yes changed
// nothing.
func (c *Control) AnswerProposal(id string, yes bool, where string) (found bool, err error) {
	c.mu.Lock()
	i := slices.IndexFunc(c.live, func(a *agent) bool {
		return a.proposes != nil && a.proposes.ID == id && !a.proposes.taken && a.ctx.Err() == nil
	})
	if i < 0 {
		c.mu.Unlock()
		return false, nil
	}
	a := c.live[i]
	p := a.proposes
	legacy, conns := c.legacy, c.productAccesses()
	if !yes {
		a.nos++
		a.noUntil = time.Now().Add(min(quiet<<min(a.nos-1, 10), mostQuiet))
		c.log("The person said no to %s, %s", words(p.wants), where)
		c.endProposal(a, saidNo)
		c.mu.Unlock()
		return true, nil
	}
	p.taken = true // and not over: nothing else is asked until this is done
	c.tell()
	c.mu.Unlock()
	p.close()

	err = c.Change(fmt.Sprintf("%s, proposed by an agent and allowed %s", words(p.wants), where), func(s *settings.Settings) error {
		shared := State{Settings: *s, Legacy: legacy, Connections: conns}.Shared()
		now, err := c.config.propose(p.wants, *s, shared)
		if err != nil || !slices.Equal(now.Lines, p.Lines) || now.Means != p.Means {
			return errMeanwhile
		}
		return s.Make(p.wants, c.sandbox)
	})
	c.mu.Lock()
	defer c.mu.Unlock()
	switch {
	case errors.Is(err, errMeanwhile):
		c.endProposal(a, saidMeanwhile)
		return true, errors.New("the settings were changed meanwhile, so this changed nothing")
	case err != nil:
		c.endProposal(a, fmt.Sprintf("The person said yes, but it couldn't be saved: %v. Nothing changed.", err))
		return true, err
	}
	a.nos, a.noUntil = 0, time.Time{}
	said := "The person changed it: " + strings.Join(p.Lines, "; ") + ". "
	if slices.ContainsFunc(p.wants, func(w settings.Wanted) bool { return w.Keeps() && !w.Is(a.settings) }) {
		said += `It counts for agents that start from now on. You keep the earlier settings until the person restarts you, in the window of Outpost or with "outpost permissions --restart". Go on as before until then.`
	} else {
		said += "It counts now."
	}
	c.endProposal(a, said)
	return true, nil
}

// endProposal ends that of an agent, which hears what came of it. It needs the lock.
func (c *Control) endProposal(a *agent, said string) {
	p := a.proposes
	p.said = said
	a.proposes, a.came = nil, p
	close(p.over)
	p.close()
	c.tell()
}

// lookAgain takes away what was proposed for settings that are other ones now. It needs the lock.
func (c *Control) lookAgain() {
	for _, a := range c.live {
		if a.proposes == nil || a.proposes.taken {
			continue
		}
		now, err := c.config.propose(a.proposes.wants, c.settings, c.withOthers(c.settings))
		if err != nil || !slices.Equal(now.Lines, a.proposes.Lines) || now.Means != a.proposes.Means {
			c.log("What %s proposed doesn't fit the settings any more", a.called())
			c.endProposal(a, saidMeanwhile)
		}
	}
}

func (h host) Wait(ctx context.Context, id string) (said string, unseen bool, err error) {
	c, a := h.c, h.a
	c.mu.Lock()
	defer c.mu.Unlock()
	if !h.seesSettings() {
		return "", false, errNoSettings
	}
	p := a.proposes
	if p == nil {
		p = a.came
	}
	if p == nil || p.ID != id {
		return "", false, errors.New("Nothing waits under that name. You heard the answer already, or Outpost was started again. Look at settings to see how it is now")
	}
	p.waits++
	c.mu.Unlock()
	select {
	case <-p.over:
	case <-p.unseen:
		unseen = true
	case <-ctx.Done():
	case <-h.ctx.Done():
	}
	c.mu.Lock()
	p.waits--
	if p.said != "" && ctx.Err() != context.Canceled && h.ctx.Err() == nil { // otherwise nobody reads it any more, and it comes with the next message
		if a.came == p {
			a.came = nil
		}
		return p.said, false, nil
	}
	return "", unseen, h.ctx.Err()
}

func (h host) Proposed() string {
	h.c.mu.Lock()
	defer h.c.mu.Unlock()
	p := h.a.came
	if p == nil || p.waits > 0 || !h.seesSettings() {
		return ""
	}
	h.a.came = nil
	return p.said
}

// seesSettings is asked for each call, here too and not only where the tools are. A helper has the host of the agent that asked it. It needs the lock.
func (h host) seesSettings() bool { return agents.SeesSettings(h.a.by, h.as.ID, h.a.kind.Way) }

var errNoSettings = errors.New("the settings aren't for this agent")

// Settings are for the agent to read.
func (h host) Settings() (string, error) {
	h.c.mu.Lock()
	sees := h.seesSettings()
	h.c.mu.Unlock()
	if !sees {
		return "", errNoSettings
	}
	s := h.c.Look()
	if s.Broken != "" {
		return "", errors.New("The settings of Outpost can't be read now, so no agent starts until the person repairs them")
	}
	h.c.mu.Lock()
	defer h.c.mu.Unlock()
	return h.c.listed(s, h.a), nil
}

// Shared says whether agents of others can run here.
func (s State) Shared() bool {
	shared := slices.ContainsFunc(s.Settings.Products, func(p settings.Product) bool { return p.Others == protocol.Yes })
	return shared && (s.Legacy || len(s.Connections) == 0) || slices.ContainsFunc(s.Connections, func(p ProductAccess) bool { return p.Allowed })
}

// held is settings.Wanted.Held, with what this computer has.
func (config Config) held(w settings.Wanted, s settings.Settings) error {
	if err := w.Held(s, config.sandbox(s)); err != nil {
		return err
	}
	lacks := ""
	switch allow := w.Value == string(protocol.Allow); {
	case w.Setting == settings.GraphicsCard && allow && !config.offersGraphics():
		return errors.New("there is no graphics card here that the setting could open")
	case w.Setting == settings.AgentBrowser && allow && s.Browser.Preferred != settings.Other:
		lacks = config.lacksFor(s.Browser.Preferred)
	case w.Setting == settings.PreferredBrowser:
		lacks = config.lacksFor(protocol.Permission(w.Value))
	}
	if lacks != "" {
		return errors.New("agents would have no browser then: " + strings.TrimSuffix(lacks, "."))
	}
	return nil
}

// listed are the settings in words for an agent. What changes nothing on this computer isn't in it, and neither is what is only the business of the person:
// where their logins and other products are, who the others are, and what they wrote about a browser of their own. It needs the lock.
func (c *Control) listed(s State, a *agent) string {
	var b strings.Builder
	say := func(format string, values ...any) { fmt.Fprintf(&b, format+"\n", values...) }
	theirs := func(setting string) string {
		cmd := settings.Wanted{Setting: setting}.Command()
		if setting == settings.TheLogins {
			return "Only the person changes it with " + cmd
		}
		return "Only the person changes it. Change it in the window or with " + cmd
	}
	// can are the values that make sense now, or why there is only the one that it has
	can := func(setting string, now string, values ...string) string {
		if (settings.Wanted{Setting: setting}).Theirs() != nil {
			return theirs(setting)
		}
		var open []string
		var why error
		for _, value := range values {
			one := settings.Wanted{Setting: setting, Value: value}
			if value != now && one.Theirs() != nil {
				continue
			}
			if err := c.config.held(one, s.Settings); err != nil && value != now {
				why = err
				continue
			}
			open = append(open, value)
		}
		if len(open) < 2 && why != nil {
			return "Nothing else now: " + why.Error()
		}
		return "Can be " + strings.Join(open, ", ")
	}
	choice := func(flag string) {
		i := slices.IndexFunc(settings.Choices, func(c settings.Choice) bool { return c.Flag == flag })
		one := settings.Choices[i].With(s.Sandbox)
		values := make([]string, len(one.Values))
		for i, v := range one.Values {
			values[i] = string(v)
		}
		now := string(one.Get(s.Settings))
		say("  %s: %s. %s. %s", flag, now, one.Label, can(flag, now, values...))
	}

	say("These settings count for all agents on this computer. Only the person changes them. You can propose what \"can be\" another value.\n")
	say("What agents may do")
	for _, one := range settings.Choices {
		opens := s.Settings.NeedsLogins() && s.Sandbox == protocol.SandboxOn
		if !one.InSandbox() && !one.OfBrowser() && !one.ForOthers() && (one.Flag != "chat-logins" || opens) {
			choice(one.Flag)
		}
	}
	if s.Shared() {
		say("Agents of others")
		for _, one := range settings.Choices {
			if one.ForOthers() {
				choice(one.Flag)
			}
		}
	}
	say("Sandbox")
	if s.Sandbox == protocol.SandboxNone {
		say("  There is none on this system, so nothing holds an agent in its folder, and the internet is open.")
	} else {
		say("  %s: %s. %s", settings.TheSandbox, s.Sandbox, theirs(settings.TheSandbox))
		for _, one := range settings.Choices {
			if one.InSandbox() && (one.Flag != settings.GraphicsCard || s.Graphics) {
				choice(one.Flag)
			}
			if one.Flag != "internet" {
				continue
			}
			counts := "They count with internet listed"
			if s.Sandbox == protocol.SandboxOn && s.Settings.Permissions.Internet == protocol.Listed {
				counts = fmt.Sprintf("Agents reach only these. Propose one with %s, or to take one off with %s", settings.AddsWebsite, settings.RemovesWebsite)
			}
			say("  websites: %s. %s", cmp.Or(strings.Join(s.Settings.Websites, ", "), "none"), counts)
		}
	}
	say("Browser that agents use themselves")
	for _, one := range settings.Choices {
		if one.OfBrowser() {
			choice(one.Flag)
		}
	}
	say("This computer")
	say("  %s: %d. How many agents run at a time. Can be 1 to %d", settings.TheLimit, s.Settings.AgentLimit, protocol.MaxAgentLimit)
	if s.Update.Kind != "" && s.Update.Kind != update.Cannot {
		say("  %s: %s. Outpost updates itself while no agent works. Can be on, off", settings.TheUpdates, cmp.Or(s.Settings.Updates, settings.Off))
	}
	var on []string
	for _, k := range s.Have {
		if k.On && k.First {
			on = append(on, k.ID+" (the default)")
		} else if k.On {
			on = append(on, k.ID)
		}
	}
	say("  %s: %s. Those that are turned on. %s", settings.TheAgents, strings.Join(on, ", "), theirs(settings.TheAgents))
	say("  %s: %s. Logins for deploying that agents can read. %s", settings.TheLogins, cmp.Or(strings.Join(settings.Kinds(s.Settings.Logins), ", "), "none"), theirs(settings.TheLogins))
	say("  %s: %s. That of the product of this chat. %s", settings.TheFolder, settings.Show(a.folder), theirs(settings.TheFolder))
	newer := ""
	if offer := s.Update.Offer(); offer != "" {
		newer = ". Version " + offer + " is there"
	}
	say("  Version %s of Outpost%s", c.config.Version, newer)

	if !a.due && c.earlier(a) {
		b.WriteString("\n" + keeps(a.settings, s.Settings))
	}
	return strings.TrimSpace(b.String())
}

// keeps says what an agent of the person still has of the settings that it started with.
func keeps(has, now settings.Settings) string {
	var other []string
	for _, one := range settings.Choices {
		if was := one.Get(has); was != one.Get(now) && !one.ForOthers() && one.Flag != "new-chat" {
			other = append(other, fmt.Sprintf("%s %s", one.Flag, was))
		}
	}
	if has.Sandbox != now.Sandbox {
		other = append(other, fmt.Sprintf("%s %s", settings.TheSandbox, has.Sandbox))
	}
	what := ""
	if len(other) > 0 {
		what = ": " + strings.Join(other, ", ")
	}
	return "You started with earlier settings, and keep them until the person restarts you" + what
}
