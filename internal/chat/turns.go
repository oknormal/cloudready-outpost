package chat

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json/v2"
	"fmt"
	"slices"
	"sync"
	"time"
)

const turnCapability = "cloudready.dev/turns"

// Turns reports runtime events on this chat's MCP connection. It keeps reports in order even if a request must be retried.
type Turns struct {
	chat     *Chat
	session  string
	measures bool
	// This server knows that subagents can go on after a turn. An older one would refuse to hear it
	background bool
	mu         sync.Mutex
	waiting    []turnReport
	beside     beside
}

// beside is whether subagents work beside the turns, as CloudReady is told.
type beside struct {
	mu      sync.Mutex
	runs    bool
	tells   bool // something tells CloudReady, until it said that none does any more
	changed chan struct{}
}

// settles is how long CloudReady isn't told that the last subagent is over, because the turn in which the agent reads its result begins then.
const settles = 3 * time.Second

type turnReport struct {
	Session  string `json:"session"`
	ID       string `json:"turn"`
	State    string `json:"state"`
	Delivery string `json:"delivery,omitempty"`
	Chat     string `json:"chat,omitempty"`
}

// EnableTurns negotiates the contract before the first listen. A server without the capability keeps its existing delivery rules.
func (c *Chat) EnableTurns(ctx context.Context) (*Turns, error) {
	if turns := c.turns.Load(); turns != nil {
		return turns, nil
	}
	hello, err := c.Hello(ctx)
	if err != nil {
		return nil, err
	}
	var feature struct {
		Version    int  `json:"version"`
		Background bool `json:"background"`
	}
	if json.Unmarshal(hello.Capabilities.Experimental[turnCapability], &feature) != nil || feature.Version != 1 {
		return nil, nil
	}
	background := feature.Background
	feature.Version = 0
	measures := json.Unmarshal(hello.Capabilities.Experimental[usageCapability], &feature) == nil && feature.Version == 1
	c.turns.CompareAndSwap(nil, &Turns{chat: c, session: turnID(), measures: measures, background: background})
	return c.turns.Load(), nil
}

// FlushTurnReports lets tools wait for the delivery that gives a reply its chat context.
func (c *Chat) FlushTurnReports(ctx context.Context) error {
	if turns := c.turns.Load(); turns != nil {
		return turns.flush(ctx)
	}
	return nil
}

func turnID() string {
	var id [16]byte
	rand.Read(id[:])
	return hex.EncodeToString(id[:])
}

// Turn is a native runtime turn. It exists locally before the runtime confirms that it started.
type Turn struct {
	turns *Turns
	id    string
	into  *Delivery
	done  chan struct{}
	end   sync.Once
	usage *Usage
}

func (t *Turns) New(into *Delivery) *Turn {
	turn := &Turn{turns: t, id: turnID(), into: into, done: make(chan struct{})}
	if t.measures && into != nil && into.ID != "" {
		turn.usage = &Usage{turn: turn, changed: make(chan struct{}, 1), over: make(chan struct{})}
	}
	return turn
}

// Usage is available only for a delivered turn with negotiated native metering.
func (t *Turn) Usage() *Usage { return t.usage }

func (t *Turn) Started(ctx context.Context) {
	t.report(ctx, "started", t.into)
	if t.usage != nil {
		go t.usage.send(context.WithoutCancel(ctx))
	}
	go func() {
		tick := time.NewTicker(time.Minute)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.done:
				return
			case <-tick.C:
				t.report(ctx, "running", nil)
			}
		}
	}()
}
func (t *Turn) Steered(ctx context.Context, into *Delivery) {
	if t.usage != nil && into != nil && into.ID != t.into.ID {
		t.usage.Invalidate()
	}
	t.report(ctx, "steered", into)
}
func (t *Turn) Deferred(ctx context.Context, into *Delivery) { t.report(ctx, "deferred", into) }
func (t *Turn) Ended(ctx context.Context, state string) {
	t.end.Do(func() { close(t.done) })
	t.report(ctx, state, nil)
	if t.usage != nil {
		t.usage.ended()
	}
}

// Background says whether subagents work beside the turns of this chat, so that it isn't shown as idle once a turn is over. While they do, it is said again
// each minute, as a turn does. That also tells a CloudReady that lost it.
func (t *Turns) Background(ctx context.Context, chat string, runs bool) {
	if !t.background {
		return
	}
	b := &t.beside
	b.mu.Lock()
	defer b.mu.Unlock()
	b.runs = runs
	if b.tells {
		select {
		case b.changed <- struct{}{}:
		default: // it looks anyway
		}
	} else if runs {
		b.tells, b.changed = true, make(chan struct{}, 1)
		go t.besides(ctx, turnReport{Session: t.session, ID: "background", State: "background", Chat: chat}, b.changed)
	}
}

// besides tells CloudReady of subagents until none works any more.
func (t *Turns) besides(ctx context.Context, r turnReport, changed chan struct{}) {
	b := &t.beside
	told := context.WithoutCancel(ctx)
	t.add(r)
	t.confirm(told)
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	var over <-chan time.Time
	for {
		select {
		case <-tick.C:
			t.add(r)
			t.confirm(told)
			continue
		case <-changed:
			b.mu.Lock()
			if b.runs {
				over = nil
			} else if over == nil {
				over = time.After(settles)
			}
			b.mu.Unlock()
			continue
		case <-over:
		case <-ctx.Done():
		}
		b.mu.Lock()
		if b.runs && ctx.Err() == nil {
			over = nil
			b.mu.Unlock()
			continue
		}
		b.tells = false
		r.State = "background_over"
		t.add(r) // before anything that starts now can be told
		b.mu.Unlock()
		t.confirm(told)
		return
	}
}

func (t *Turn) report(ctx context.Context, state string, into *Delivery) {
	if (state == "steered" || state == "deferred") && into == nil {
		return
	}
	r := turnReport{Session: t.turns.session, ID: t.id, State: state}
	if t.into != nil {
		r.Chat = t.into.Chat
	}
	if into != nil {
		r.Delivery, r.Chat = into.ID, into.Chat
	}
	t.turns.add(r)
	t.turns.confirm(ctx)
}

// add has it reported after all that CloudReady hasn't confirmed yet. What is said again each minute isn't added twice.
func (t *Turns) add(r turnReport) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if r.State == "running" && len(t.waiting) > 0 || r.State == "background" && slices.Contains(t.waiting, r) {
		return
	}
	t.waiting = append(t.waiting, r)
}

func (t *Turns) confirm(ctx context.Context) {
	if err := t.flush(ctx); err != nil && ctx.Err() == nil {
		t.chat.host.Log("CloudReady hasn't confirmed a turn update: %v", err)
	}
}

func (t *Turns) flush(ctx context.Context) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	for len(t.waiting) > 0 {
		attempt, cancel := context.WithTimeout(ctx, 5*time.Second)
		raw, err := t.chat.Ask(attempt, "tools/call", map[string]any{"name": "report_turn", "arguments": t.waiting[0]})
		cancel()
		if err != nil {
			return err
		}
		var result struct {
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
			Meta map[string]string `json:"_meta"`
		}
		if err := json.Unmarshal(raw, &result); err != nil {
			return fmt.Errorf("invalid turn acknowledgement: %w", err)
		}
		switch result.Meta[turnCapability] {
		case "recorded":
			t.waiting = t.waiting[1:]
		case "obsolete":
			t.waiting = t.waiting[1:]
			if len(result.Content) > 0 {
				t.chat.host.Log("CloudReady refused a turn update: %s", result.Content[0].Text)
			}
		default:
			return fmt.Errorf("CloudReady did not acknowledge the %s update", t.waiting[0].State)
		}
	}
	return nil
}
