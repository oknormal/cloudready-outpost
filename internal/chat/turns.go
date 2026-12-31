package chat

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json/v2"
	"fmt"
	"sync"
	"time"
)

const turnCapability = "cloudready.dev/turns"

// Turns reports runtime events on this chat's MCP connection. It keeps reports in order even if a request must be retried.
type Turns struct {
	chat     *Chat
	session  string
	measures bool
	mu       sync.Mutex
	waiting  []turnReport
}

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
		Version int `json:"version"`
	}
	if json.Unmarshal(hello.Capabilities.Experimental[turnCapability], &feature) != nil || feature.Version != 1 {
		return nil, nil
	}
	feature.Version = 0
	measures := json.Unmarshal(hello.Capabilities.Experimental[usageCapability], &feature) == nil && feature.Version == 1
	c.turns.CompareAndSwap(nil, &Turns{chat: c, session: turnID(), measures: measures})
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
		turn.usage = &Usage{turn: turn, changed: make(chan struct{}, 1)}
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
	t.turns.mu.Lock()
	if state != "running" || len(t.turns.waiting) == 0 {
		t.turns.waiting = append(t.turns.waiting, r)
	}
	t.turns.mu.Unlock()
	if err := t.turns.flush(ctx); err != nil && ctx.Err() == nil {
		t.turns.chat.host.Log("CloudReady hasn't confirmed a turn update: %v", err)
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
