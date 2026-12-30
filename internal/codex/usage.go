package codex

import "github.com/oknormal/cloudready-outpost/internal/chat"

type tokenUsage struct {
	Input  *int64 `json:"inputTokens"`
	Output *int64 `json:"outputTokens"`
	Cached *int64 `json:"cachedInputTokens"`
}

// runUsage observes the first prompt of a fresh dedicated thread. Codex totals
// include the thread's history, so a resumed or previously used thread has no
// measured zero baseline here.
type runUsage struct {
	sink    *chat.Usage
	turn    string
	latest  *chat.Tokens
	missing bool
}

func (u *runUsage) record(turn string, counts tokenUsage) {
	if counts.Input == nil || counts.Output == nil || counts.Cached == nil {
		u.incomplete()
		return
	}
	next := chat.Tokens{Input: *counts.Input, Output: *counts.Output, Cached: counts.Cached}
	if !next.Valid() || u.turn != "" && u.turn != turn {
		u.incomplete()
		return
	}
	if old := u.latest; old != nil {
		if next.Input <= old.Input && next.Output <= old.Output && *next.Cached <= *old.Cached {
			return // A repeated or older cumulative reading.
		}
		if next.Input < old.Input || next.Output < old.Output || *next.Cached < *old.Cached {
			u.incomplete()
			return
		}
	}
	u.turn, u.latest = turn, &next
	u.sink.Update(u.tokens())
}

func (u *runUsage) incomplete() {
	// Child threads do not have a verified baseline or complete usage stream on
	// this connection. A conflicting reading also leaves coverage uncertain.
	u.missing = true
	u.sink.Update(nil)
}

func (u *runUsage) tokens() *chat.Tokens {
	if u.missing {
		return nil
	}
	return u.latest
}
