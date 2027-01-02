package codex

import (
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/chat"
)

// What a run used is either all of it, or nothing is said: a number that leaves something out would be taken for the whole.
func TestUsageIsWholeOrNothing(t *testing.T) {
	type reading struct {
		turn                  string
		input, output, cached int64
	}
	of := func(r reading) tokenUsage { return tokenUsage{Input: &r.input, Output: &r.output, Cached: &r.cached} }
	for name, c := range map[string]struct {
		readings []reading
		then     func(*runUsage)
		want     *reading
	}{
		"nothing came":               {},
		"it grows":                   {readings: []reading{{"a", 10, 1, 5}, {"a", 30, 4, 20}}, want: &reading{"a", 30, 4, 20}},
		"the same again":             {readings: []reading{{"a", 10, 1, 5}, {"a", 10, 1, 5}}, want: &reading{"a", 10, 1, 5}},
		"an older one comes late":    {readings: []reading{{"a", 30, 4, 20}, {"a", 10, 1, 5}}, want: &reading{"a", 30, 4, 20}},
		"one number goes back":       {readings: []reading{{"a", 30, 4, 20}, {"a", 40, 3, 20}}},
		"of another turn":            {readings: []reading{{"a", 30, 4, 20}, {"b", 40, 5, 20}}},
		"more from a cache than all": {readings: []reading{{"a", 30, 4, 31}}},
		"below zero":                 {readings: []reading{{"a", -1, 4, 0}}},
		"a part is missing": {readings: []reading{{"a", 30, 4, 20}}, then: func(u *runUsage) {
			u.record("a", tokenUsage{Input: new(int64), Output: new(int64)})
		}},
		"a helper worked too": {readings: []reading{{"a", 30, 4, 20}}, then: func(u *runUsage) {
			u.incomplete()
			u.record("a", of(reading{"a", 50, 5, 20})) // and a later number doesn't make up for it
		}},
	} {
		u := &runUsage{sink: &chat.Usage{}}
		for _, r := range c.readings {
			u.record(r.turn, of(r))
		}
		if c.then != nil {
			c.then(u)
		}
		got := u.tokens()
		if (got == nil) != (c.want == nil) || got != nil && (got.Input != c.want.input || got.Output != c.want.output || *got.Cached != c.want.cached) {
			t.Errorf("%s: %+v", name, got)
		}
	}
}
