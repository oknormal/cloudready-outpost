//go:build !linux

package hold

// Only agents that Outpost has no code for need this, and those only run on Linux yet.
func processes(int) Processes { return nil }

func kill(int) {}
