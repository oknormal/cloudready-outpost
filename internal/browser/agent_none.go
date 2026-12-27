//go:build !linux

package browser

import (
	"context"
)

// On a Mac, the sandbox of a window doesn't hold what this needs: its gate is a port that every program of the computer can use, and its browser runs
// without the sandbox that it has for its pages. On Windows there is no sandbox for a browser.

func (*guarded) guardForAgent(context.Context, Config, Server, kind) error { return ErrNone }

// LacksForAgents says what is in the way of a browser that agents use, for the person, or nothing.
func LacksForAgents(bool, func() []string) string {
	return "Outpost can’t start a browser for agents on this system. It has a safe sandbox for that only on Linux."
}
