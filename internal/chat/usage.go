package chat

import (
	"context"
	"encoding/json/v2"
	"errors"
	"sync"
	"time"
)

const usageCapability = "cloudready.dev/usage"

// Tokens is measured provider usage. Cached input is already included in Input.
type Tokens struct {
	Input  int64  `json:"input"`
	Output int64  `json:"output"`
	Cached *int64 `json:"cached,omitempty"`
}

// Valid checks the exact counter range supported by the server.
func (t Tokens) Valid() bool {
	const max = 1<<53 - 1
	return t.Input >= 0 && t.Input <= max && t.Output >= 0 && t.Output <= max &&
		(t.Cached == nil || *t.Cached >= 0 && *t.Cached <= t.Input)
}

type usageReport struct {
	Session  string  `json:"session"`
	Turn     string  `json:"turn"`
	Delivery string  `json:"delivery"`
	Chat     string  `json:"chat,omitempty"`
	Sequence int     `json:"sequence"`
	Final    bool    `json:"final"`
	Complete bool    `json:"complete"`
	Tokens   *Tokens `json:"tokens,omitempty"`
}

// Usage keeps only the latest cumulative snapshot. The native delivery is the
// identity of the measurement, including when the MCP connection reconnects.
type Usage struct {
	turn    *Turn
	changed chan struct{}

	mu         sync.Mutex
	sequence   int
	tokens     *Tokens
	confirmed  *Tokens
	end        time.Time
	incomplete bool
	over       chan struct{} // closed with the end of the turn
}

// Update records usage so far. Nil withdraws a count whose coverage is uncertain.
func (u *Usage) Update(tokens *Tokens) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.incomplete || !u.end.IsZero() || sameTokens(tokens, u.tokens) {
		return
	}
	u.tokens = copyTokens(tokens)
	u.notify()
}

// Finish records the provider's terminal measurement before the turn ends.
// A lost runtime has no such measurement, even if it supplied a partial count.
func (u *Usage) Finish(tokens *Tokens) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if !u.incomplete {
		u.confirmed = copyTokens(tokens)
	}
}

// Invalidate discards counts when part of the work cannot be attributed to this delivery.
func (u *Usage) Invalidate() {
	u.mu.Lock()
	defer u.mu.Unlock()
	if !u.incomplete && u.end.IsZero() {
		u.incomplete = true
		u.tokens, u.confirmed = nil, nil
		u.notify()
	}
}

func (u *Usage) ended() {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.end.IsZero() {
		u.end = time.Now()
		u.tokens = u.confirmed
		u.notify()
		close(u.over)
	}
}

func copyTokens(tokens *Tokens) *Tokens {
	if tokens == nil || !tokens.Valid() {
		return nil
	}
	copy := *tokens
	if copy.Cached != nil {
		cached := *copy.Cached
		copy.Cached = &cached
	}
	return &copy
}

func sameTokens(a, b *Tokens) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	if a.Input != b.Input || a.Output != b.Output {
		return false
	}
	if a.Cached == nil || b.Cached == nil {
		return a.Cached == nil && b.Cached == nil
	}
	return *a.Cached == *b.Cached
}

func (u *Usage) notify() {
	u.sequence++
	select {
	case u.changed <- struct{}{}:
	default:
	}
}

// final is how long the last count of a turn is tried, and often is how often then.
const (
	final = 20 * time.Second
	often = 2 * time.Second
)

// send stays off the runtime's event reader and never gates a reply or outcome.
// A failed request is retried with the same sequence unless a newer snapshot exists.
func (u *Usage) send(ctx context.Context) {
	t := u.turn
	accepted := 0
	for range u.changed {
		for try := 0; ; try++ {
			u.mu.Lock()
			sequence, tokens, end := u.sequence, u.tokens, u.end
			u.mu.Unlock()
			if sequence == accepted {
				break
			}
			report := usageReport{
				Session: t.turns.session, Turn: t.id, Delivery: t.into.ID, Chat: t.into.Chat,
				Sequence: sequence, Tokens: tokens, Final: !end.IsZero(), Complete: tokens != nil,
			}
			err := t.turns.recordUsage(ctx, report)
			if err == nil {
				if report.Final {
					return
				}
				accepted = sequence
				break
			}
			pause, over := t.turns.chat.pause(try), u.over
			if report.Final {
				if time.Since(end) >= final {
					t.turns.chat.host.Log("CloudReady hasn't confirmed the final token usage: %v", err)
					return
				}
				pause, over = min(pause, often), nil
			}
			select {
			case <-over:
			case <-time.After(pause):
			}
		}
	}
}

func (t *Turns) recordUsage(ctx context.Context, report usageReport) error {
	attempt, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := t.flush(attempt); err != nil {
		return err
	}
	raw, err := t.chat.Ask(attempt, "tools/call", map[string]any{"name": "report_usage", "arguments": report})
	if err != nil {
		return err
	}
	var result struct {
		Meta map[string]string `json:"_meta"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		return err
	}
	switch result.Meta[usageCapability] {
	case "recorded", "obsolete":
		return nil
	default:
		return errors.New("CloudReady did not acknowledge token usage")
	}
}
