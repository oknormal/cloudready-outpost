package fake

import (
	"runtime"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/agents"
)

// Everywhere lets the tests of a package start agents that Outpost has no code for on each system, also where they are still off. It is for init.
func Everywhere() {
	for _, boxed := range []bool{false, true} {
		agents.Tried[agents.Place{System: runtime.GOOS, Boxed: boxed}] = true
	}
}

// Holds leaves a test out where the sandbox can't hold such an agent.
func Holds(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "darwin" {
		t.Skip("the sandbox of a Mac only has commands in it")
	}
}
