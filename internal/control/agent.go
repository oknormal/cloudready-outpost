package control

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
	"github.com/oknormal/cloudready-outpost/internal/terminals"
)

// ---- Agents

// agent is one that is here. Its fields are under the lock of the Control.
type agent struct {
	launchedRun   string
	endedRuns     map[string]protocol.Runtime
	policy        *protocol.Policy
	role          protocol.Role
	runtime       *protocol.Runtime
	generation    int64
	policyRequest string
	catalog       []agents.ModelInfo
	policyRead    bool
	refreshes     map[string]chan *protocol.Policy
	apply         *policyApply
	replaces      string

	scope             *productLink
	start, chat, name string
	kind              settings.Kind
	by                string // the name of whose agent it is, or empty for one of the runner. chat and name are empty then
	whose             string // the id of that person, which is what their permissions go by
	product           protocol.Product
	folder            string              // all that it can open
	only              bool                // that is only for this product
	project           string              // where it works, in folder
	inside            bool                // it is at work there, and doesn't only wait
	settings          settings.Settings   // that it started with. See may for what counts
	prompt            string              // what who runs this computer wrote for all agents, as this one gets it. Only in memory
	browser           protocol.ForBrowser // what it may use a browser for, and what who runs this computer wrote about that. Only in memory
	logins            []string            // for deploying, that a command of it can get
	state             protocol.State
	since             time.Time // CloudReady asked for it
	key               string
	until             time.Time     // when the key is over, by the clock on the wall
	newKey            chan struct{} // closes when the key comes that was asked for
	asks              []*request
	answered          map[string]bool // what the runner said here, for an answer of CloudReady that comes too late
	needs             []*need
	places            chan struct{} // for what it asks at once
	decided           chan bool
	reconnected       chan struct{}
	watchedReconnect  bool
	interrupted       chan struct{} // the person sent it a message to read now
	notified          chan struct{} // or any other one
	working           bool
	left              bool                // something runs that it left in the background
	page              func() error        // shows its page, when it has one
	takes             *terminals.Terminal // the agent in a terminal that it takes over from
	closing           bool                // that one is being ended
	session           string              // the one that its program is in, to go on with it
	end               context.CancelFunc  // ends its program, and not the agent
	due               bool                // it is to be started again, or that is going on
	anew              bool                // its program has to end for that, or did, and the next one hasn't begun
	back              chan struct{}       // closes when it is there again
	ctx               context.Context
	stop              context.CancelFunc
	cut               bool // it only stops because Outpost ends: nobody had stopped it before
	gone              chan struct{}
	helpers           []*helper // that do something for it now
	memory            memories
	proposes          *proposal // for the settings, while it waits for the person
	came              *proposal // one that is over, until the agent heard what came of it
	nos               int       // how often the person said no to one since the last yes
	noUntil           time.Time // it can't propose anything before that
}

type refusal struct {
	name string
	by   *agent
}

// request is something that the person has to decide in the chat.
type request struct {
	message protocol.AskPerson
	answer  chan agents.Answer
	over    chan error // it doesn't wait any more, because the permissions changed. With nil, it has to be asked anew
	logins  []string   // by name, when it is about these. See agents.Host.AskLogins
	runner  bool       // who runs the computer answers it, whatever the settings say
}

// need is why an agent can't go on by itself.
type need struct {
	message protocol.Needs
	choice  chan protocol.Choice // only for a Safeguard. It closes when CloudReady can't ask that
}

func (n *need) cant() {
	if n.choice != nil {
		close(n.choice)
		n.choice = nil
	}
}

// needKinds is how many Needs an agent can have that don't take a place: one of each kind but Safeguard.
const needKinds = 3

// most is the need where the person can do the most.
func (a *agent) most() protocol.Need {
	for _, kind := range []protocol.Need{protocol.Safeguard, protocol.Unknown, protocol.TurnFailed, protocol.UsageLimit} {
		if slices.ContainsFunc(a.needs, func(n *need) bool { return n.message.Kind == kind }) {
			return kind
		}
	}
	return ""
}

// productOf is the name of its product now. It can have another one since the agent started.
func (c *Control) productOf(a *agent) string {
	if p := c.settings.Product(a.product.ID); p != nil {
		return c.settings.NameOf(*p)
	}
	return a.product.Name
}

// calls is Agent.Called. With more than one of the same kind for a product, it says since when that one is there.
func (c *Control) calls(a *agent) string {
	if !a.unnamed() {
		return ""
	}
	name, at := a.kind.Name+" in "+c.productOf(a), ""
	for _, other := range c.live {
		if other == a || !other.unnamed() || other.product.ID != a.product.ID || other.kind.Name != a.kind.Name {
			continue
		}
		if at == "" {
			at = "15:04"
		}
		if other.since.Format("Jan 2 15:04") == a.since.Format("Jan 2 15:04") {
			at = "15:04:05"
		}
	}
	if at == "" {
		return name
	}
	if a.since.Format("Jan 2") != time.Now().Format("Jan 2") {
		at = "Jan 2, " + at
	}
	return name + since + a.since.Format(at)
}

const since = ", since "

// inSentence is a name of calls in the middle of a sentence.
func inSentence(name string) string {
	if strings.Contains(name, since) {
		return name + ","
	}
	return name
}

// unnamed says that CloudReady doesn't tell whose agent it is, which it never does on a connection of one product.
func (a *agent) unnamed() bool { return a.by != "" && a.whose == a.start }

func (a *agent) about() string {
	which := ""
	if a.kind.ID != protocol.ClaudeCode {
		which = " (" + a.kind.ID + ")"
	}
	return fmt.Sprintf("%s%s about %s, in %s", theAgent(a.by, a.whose, a.start, a.chat), which, a.product.Name, settings.Show(a.project))
}

// who is the chat of an agent, or whose it is.
func (a *agent) who() string {
	if a.unnamed() {
		return "agent " + a.start
	}
	if a.by != "" {
		return Whose(a.by)
	}
	return "chat " + a.chat
}

// called is the same at the start of a line.
func (a *agent) called() string {
	if a.unnamed() {
		return "Agent " + a.start
	}
	if a.by != "" {
		return Whose(a.by)
	}
	return "Chat " + a.chat
}

func theAgent(by, whose, start, chat string) string {
	if by != "" && whose == start {
		return "the agent " + start
	}
	if by != "" {
		return Whose(by)
	}
	return "the agent for chat " + chat
}

// Whose is how an agent of someone else is called everywhere: only its person knows what its chat is about.
func Whose(by string) string { return by + "'s agent" }

func (a *agent) take(key string, lasts int) {
	a.key, a.until = key, time.Now().Round(0).Add(time.Duration(lasts)*time.Millisecond)
}

// decide only counts the first answer.
func (a *agent) decide(yes bool) bool {
	if a.state != protocol.Waiting {
		return false
	}
	select {
	case a.decided <- yes:
		return true
	default:
		return false
	}
}

func (a *agent) localID() string {
	if a.scope != nil {
		return "scope:" + a.scope.id() + ":" + a.scope.record.Computer + ":" + a.start
	}
	return a.start
}

func (c *Control) find(start string) *agent {
	if i := slices.IndexFunc(c.live, func(a *agent) bool { return a.localID() == start }); i >= 0 {
		return c.live[i]
	}
	return nil
}

func (c *Control) findOn(scope *productLink, start string) *agent {
	if i := slices.IndexFunc(c.live, func(a *agent) bool { return a.scope == scope && a.start == start }); i >= 0 {
		return c.live[i]
	}
	return nil
}

// told is what CloudReady hears about an agent while it is here.
func (a *agent) told() protocol.AgentState {
	return protocol.AgentState{Start: a.start, State: a.state, Agent: a.kind.ID}
}
