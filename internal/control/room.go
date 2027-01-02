package control

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"strings"
	"time"

	ram "github.com/oknormal/cloudready-outpost/internal/memory"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

// The memory of this computer: the limits that agents have there, a new one that waits until there is room, and an agent that asks for a higher limit. See the
// package memory for who holds them to that.
//
// That question goes another way than all others. It never goes to CloudReady, which doesn't know it, so nothing that comes from there can answer it. Only
// Answer does, which is for the person at this computer. No permission counts for it, so it is asked each time.

// AskedMemory is what such a question is about. It is no permission, and never in a message.
const AskedMemory protocol.Asked = "memory"

const (
	// opensFor is how long the question waits for the person.
	opensFor = time.Hour
	// refusedFor is how long an agent can't ask again after a no.
	refusedFor = 10 * time.Minute
	// tellsFor is how long people see that something was ended.
	tellsFor = time.Hour
)

// memories is what an agent has to do with it.
type memories struct {
	waits   ram.Waits // why it doesn't start yet
	ended   string    // what was ended for its memory last
	at      time.Time // and when
	asked   *memoryQuestion
	refused time.Time
}

// MoreMemory has the numbers of a question, in bytes.
type MoreMemory struct {
	Limit  int64 `json:"limit"` // that it has now
	Wants  int64 `json:"wants"`
	Uses   int64 `json:"uses"`
	Free   int64 `json:"free"`   // on this computer
	Agents int64 `json:"agents"` // the limit of all agents together
}

type memoryQuestion struct {
	id      string
	wants   int64
	reason  string
	since   time.Time
	over    chan struct{} // closes when it was answered, or doesn't wait any more
	said    string        // for the agent, and so is no
	no      error
	numbers MoreMemory
}

// guard begins to hold agents to their limits. What it gives ends that, once no agent is left.
func (c *Control) guard() (over func()) {
	g := c.config.Memory
	if g == nil {
		return func() {}
	}
	g.Open(c.log, c.outOfMemory)
	c.mu.Lock()
	c.limitMemory()
	c.mu.Unlock()
	ctx, end := context.WithCancel(context.Background())
	gone := make(chan struct{})
	go func() {
		defer close(gone)
		g.Run(ctx)
	}()
	return func() {
		end()
		<-gone
	}
}

func (c *Control) limitMemory() {
	if g := c.config.Memory; g != nil {
		g.Set(c.settings.Memory(g.State().Total))
	}
}

// SetMemoryLimit changes how much memory all agents can use together. It counts at once, also for those that run.
func (c *Control) SetMemoryLimit(value, where string) error {
	return c.Change(fmt.Sprintf("the memory limit is %s, %s", value, where), func(s *settings.Settings) error { return s.SetMemoryLimit(value) })
}

// room waits until there is memory for one more agent.
func (c *Control) room(ctx context.Context, a *agent) error {
	return c.config.Memory.Wait(ctx, func(why ram.Waits) { c.waits(a, "", why) })
}

// waits shows why an agent doesn't start yet, or one that helps it.
func (c *Control) waits(a *agent, helper string, why ram.Waits) {
	c.mu.Lock()
	defer c.mu.Unlock()
	a.memory.waits = why
	who := a.about()
	if helper != "" {
		who = helper + ", for " + a.about()
	}
	if why != "" {
		c.log("Not started yet: %s. %s", who, why)
	}
	c.tell()
}

// outOfMemory hears that something was ended.
func (c *Control) outOfMemory(k ram.Kill) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, a := range c.live {
		if a.start == k.Key {
			a.memory.ended, a.memory.at = k.ForPeople(a.by == ""), time.Now()
			c.log("%s: %s", a.called(), a.memory.ended)
			c.tell()
			return
		}
	}
	c.log("%s", k.ForPeople(false))
}

func (a *agent) lately() string {
	if time.Since(a.memory.at) > tellsFor {
		return ""
	}
	return a.memory.ended
}

// asksPerson is how many requests wait for the person in the chat.
func (a *agent) asksPerson() (n int) {
	for _, q := range a.asks {
		if q.message.To != protocol.ToRunner {
			n++
		}
	}
	return n
}

// forgetMemory is for an agent that is over: its question goes, and so does what it was allowed.
func (c *Control) forgetMemory(a *agent) {
	if q := a.memory.asked; q != nil {
		c.settleMemory(a, q, "", context.Canceled)
	}
	c.config.Memory.Forget(a.start)
}

func (c *Control) settleMemory(a *agent, q *memoryQuestion, said string, no error) {
	if a.memory.asked == q {
		a.memory.asked = nil
		q.said, q.no = said, no
		close(q.over)
	}
}

// MoreMemory is the one of agents.Remembering.
func (h host) MoreMemory(ctx context.Context, limit int64, reason string) (string, error) {
	c, a, g := h.c, h.a, h.c.config.Memory
	c.mu.Lock()
	if err := h.ctx.Err(); err != nil {
		c.mu.Unlock()
		return "", err
	}
	q := a.memory.asked
	if q == nil {
		now := g.Now(a.start)
		if err := mayAsk(a, now, limit); err != nil {
			c.mu.Unlock()
			return "", err
		}
		q = &memoryQuestion{id: "memory_" + strings.ToLower(rand.Text()), wants: limit, reason: reason, since: time.Now(), over: make(chan struct{}),
			numbers: MoreMemory{Limit: now.Limit, Wants: limit, Uses: now.Use, Free: now.Free, Agents: now.All}}
		a.memory.asked = q
		c.log("Asked for %s, as %s: a memory limit of %s in place of %s", a.who(), q.id, ram.Text(limit), ram.Text(now.Limit))
		c.tell()
		y := a.asMemory(q)
		y.Called = c.calls(a)
		go c.showMemory(a, q, y)
	}
	c.mu.Unlock()
	select {
	case <-q.over:
		return q.said, q.no
	case <-h.ctx.Done():
		return "", h.ctx.Err()
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

// mayAsk says why the person isn't asked at all.
func mayAsk(a *agent, now ram.Now, limit int64) error {
	switch {
	case !now.On():
		return errors.New("there is no memory limit on this computer now, so nothing has to be allowed")
	case limit <= now.Limit:
		return fmt.Errorf("your limit is %s already, and you use %s now", ram.Text(now.Limit), ram.Text(now.Use))
	case time.Since(a.memory.refused) < refusedFor:
		return errors.New("the person said no a moment ago, so don't ask again now. Do it with less memory, or say in the chat what you can't do")
	case limit > now.Most && now.Most <= now.Limit:
		return fmt.Errorf("you can't have more than your %s now: all agents on this computer can use %s together, and the others need the rest. Try it later, or do it with less. The person can change the limit of all in the settings of Outpost, under General", ram.Text(now.Limit), ram.Text(now.All))
	case limit > now.Most:
		return fmt.Errorf("that is too much. You can ask for %s at most now: all agents on this computer can use %s together, and others need some of it. The person can change the limit of all in the settings of Outpost, under General", ram.Text(now.Most), ram.Text(now.All))
	}
	return nil
}

// showMemory has the question on the desktop until it is answered, or nobody did in all that time.
func (c *Control) showMemory(a *agent, q *memoryQuestion, y Yours) {
	ctx, over := context.WithTimeout(a.ctx, opensFor)
	defer over()
	go func() {
		select {
		case <-q.over:
			over()
		case <-ctx.Done():
		}
	}()
	c.askHere(ctx, a, y)
	<-ctx.Done()
	c.mu.Lock()
	defer c.mu.Unlock()
	if a.memory.asked == q && a.ctx.Err() == nil {
		c.log("Nobody answered %s", q.id)
		c.settleMemory(a, q, "", errors.New("the person didn't answer in an hour, so your limit stays as it is. Do it with less memory, or say in the chat what you can't do"))
		c.tell()
	}
}

// answerMemory is what the person at this computer said. It says whether there was such a question.
func (c *Control) answerMemory(id string, allow bool) bool {
	for _, a := range c.live {
		q := a.memory.asked
		if q == nil || q.id != id {
			continue
		}
		if allow {
			c.config.Memory.Raise(a.start, q.wants)
			c.log("Allowed on this computer: %s, a memory limit of %s for %s", id, ram.Text(q.wants), a.who())
			c.settleMemory(a, q, fmt.Sprintf("The person allowed it. You and all that you start can use %s together from now on, until you end.", ram.Text(c.config.Memory.Now(a.start).Limit)), nil)
		} else {
			a.memory.refused = time.Now()
			c.log("Not allowed on this computer: %s, more memory for %s", id, a.who())
			c.settleMemory(a, q, "", fmt.Errorf("the person said no, so your limit stays at %s. Do it with less memory, or say in the chat what you can't do. Don't ask again for it", ram.Text(c.config.Memory.Now(a.start).Limit)))
		}
		c.tell()
		return true
	}
	return false
}

func (a *agent) asMemory(q *memoryQuestion) Yours {
	return Yours{Request: q.id, By: a.by, Product: a.product.Name, ProductID: a.product.ID, Permission: AskedMemory, Exact: q.reason, Folder: settings.Show(a.project), Logins: []string{}, Since: q.since,
		Memory: &q.numbers, Name: a.name}
}

// Title is that of a question about memory.
func (y Yours) Title() string {
	who := "an agent"
	if y.By != "" {
		who = y.Who()
	}
	return fmt.Sprintf("Let %s use up to %s of memory?", who, ram.Text(y.Memory.Wants))
}

func (m MoreMemory) about(y Yours) string {
	where := fmt.Sprintf("%s, in %s.", y.Product, y.Folder)
	if y.By == "" {
		where = fmt.Sprintf("“%s”: %s", cmp.Or(protocol.OneLine(y.Name, 80), "New chat"), where)
	}
	return fmt.Sprintf("%s\nIts limit is %s now, and it uses %s. It asks for %s, until it ends.\nFree on this computer: %s. All agents together can use %s.\nThe reason is in the words of the agent.",
		where, ram.Text(m.Limit), ram.Text(m.Uses), ram.Text(m.Wants), ram.Text(m.Free), ram.Text(m.Agents))
}

// OfAgent says whether a process of this computer was started by an agent. Such a one can't answer for the person.
func (c *Control) OfAgent(pid int) bool { return c.config.Memory.Has(pid) }
