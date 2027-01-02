package control

import (
	"slices"

	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
)

func (c *Control) key(scope *productLink, m protocol.Key) {
	if a := c.findOn(scope, m.Start); a != nil && a.newKey != nil {
		a.take(m.Key, m.Lasts)
		close(a.newKey)
		a.newKey = nil
	}
}

func (c *Control) answer(scope *productLink, m protocol.Answer) {
	for _, a := range c.live {
		if a.scope != scope {
			continue
		}
		for i, q := range a.asks {
			if q.message.Request != m.Request {
				continue
			}
			if q.message.To == protocol.ToRunner && m.Allow {
				if scope != nil && !scope.canApprove(m.By) {
					return
				}
				if scope == nil {
					if pending := c.productLinks[a.product.ID]; pending != nil && pending.handingOff() {
						return
					}
				}
			}
			// An answer of CloudReady only opens a login when that is allowed, and when it could show which one
			logins := !c.loginsClosed(a) && (q.logins == nil || len(q.message.Logins) > 0 && c.speaksFor(a) >= protocol.Sharing)
			c.answers(a, i, agents.Answer{Allow: m.Allow, Logins: m.Allow && logins}, "")
			return
		}
		if counts, here := a.answered[m.Request]; here && c.speaksFor(a) >= protocol.Sharing {
			c.log("The answer to %s came too late: it was answered on this computer", m.Request)
			c.sendFor(a, protocol.Answered{Request: m.Request, Allow: counts})
			return
		}
	}
}

// answers passes on what somebody said. It counts once.
func (c *Control) answers(a *agent, i int, answer agents.Answer, where string) {
	q := a.asks[i]
	a.asks = slices.Delete(a.asks, i, i+1)
	said := "no"
	if answer.Allow {
		said = "yes, once"
	}
	c.log("The answer for %s to %s (%s)%s: %s", a.who(), q.message.Request, q.message.Permission, where, said)
	q.answer <- answer
	c.applyIfSafe(a)
	c.tell()
}

// choose is what the person chose. It only counts for a Safeguard that waits for it, so only once.
func (c *Control) choose(scope *productLink, m protocol.Choose) {
	for _, a := range c.live {
		if a.scope != scope {
			continue
		}
		for _, n := range a.needs {
			if n.message.Request != m.Request || n.choice == nil {
				continue
			}
			c.log("The choice for %s to %s: %s", a.who(), m.Request, m.Choice)
			a.needs = slices.DeleteFunc(a.needs, func(one *need) bool { return one == n })
			n.choice <- m.Choice
			c.applyIfSafe(a)
			c.tell()
			return
		}
	}
	c.log("Ignored a choice for %s, which doesn't wait for one", m.Request)
}

// raise tells CloudReady about a need. One that doesn't know them isn't told.
func (c *Control) raise(a *agent, n *need) {
	a.needs = append(a.needs, n)
	if c.speaksFor(a) >= protocol.Needing {
		c.sendFor(a, n.message)
	}
	c.log("%s needs the person, as %s: %s", a.called(), n.message.Request, n.message.Kind)
	c.tell()
}

// drop takes it back, if it is still there.
func (c *Control) drop(a *agent, n *need) {
	i := slices.Index(a.needs, n)
	if i < 0 {
		return
	}
	a.needs = slices.Delete(a.needs, i, i+1)
	c.applyIfSafe(a)
	if c.speaksFor(a) >= protocol.Needing {
		c.sendFor(a, protocol.Withdraw{Request: n.message.Request})
	}
	c.tell()
}
