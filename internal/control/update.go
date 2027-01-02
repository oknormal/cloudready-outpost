package control

import (
	"slices"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/update"
)

// Busy says whether an end of Outpost would interrupt something now, how many agents work, and how many are here. An agent that only listens in its chat loses
// nothing: it comes back there. One with a command or a subagent in the background is at work, and so is one that waits for an answer to go on with a command.
func (c *Control) Busy() (busy bool, working, agents int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, a := range c.live {
		if a.state == protocol.Waiting { // it hasn't started, and CloudReady asks for it again
			continue
		}
		agents++
		if a.state != protocol.Running || a.working || a.left || a.due || a.closing || len(a.helpers) > 0 || len(a.asks) > 0 || slices.ContainsFunc(a.needs, func(n *need) bool { return n.choice != nil }) {
			working++
		}
	}
	t := c.trial
	testing := t != nil && (t.Step == Testing || t.Step == Asking && time.Since(t.asked) < time.Hour) // nobody may ever answer
	return working > 0 || c.moving != nil || c.undoing || c.choosing || c.limiting || c.asked != "" || testing || c.pairing.busy, working, agents
}

// SetUpdate says what is known about a newer version, for the window and for CloudReady.
func (c *Control) SetUpdate(is update.State) {
	c.mu.Lock()
	defer c.mu.Unlock()
	was := c.update
	if was == is {
		return
	}
	c.update = is
	if was.Kind != is.Kind || was.Latest != is.Latest || !was.Since.Equal(is.Since) || was.Days != is.Days { // the rest is only for the person here
		c.tellUpdate()
		for _, p := range c.productLinks {
			p.tellUpdate()
		}
	}
	c.tell()
}

// tellUpdate tells CloudReady. While there is no connection, the next one starts with it.
func (c *Control) tellUpdate() {
	if c.speaks >= protocol.Updating && c.update.Kind != "" {
		c.out.Put(c.updateMessage())
	}
}

func (p *productLink) tellUpdate() {
	if p.out != nil && p.control.update.Kind != "" {
		p.out.Put(p.control.updateMessage())
	}
}

func (c *Control) updateMessage() protocol.Update {
	is := c.update
	m := protocol.Update{State: protocol.UpdateState(is.Kind), Latest: is.Latest}
	if is.Latest != "" {
		m.Since = protocol.Moment(is.Since)
	}
	return m
}

// AskUpdate is the button "Update". The person is asked before anything is interrupted.
func (c *Control) AskUpdate() {
	if c.config.Update != nil {
		c.config.Update(false, "")
	}
}

// UpdateNow is for someone who was asked already, about this version.
func (c *Control) UpdateNow(version string) {
	if c.config.Update != nil {
		c.config.Update(true, version)
	}
}

// CheckUpdate is the button "Check now". It comes back when State.Update says what came of it, which can take a minute.
func (c *Control) CheckUpdate() {
	if c.config.Check != nil {
		c.config.Check()
	}
}
