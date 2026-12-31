// Stands in for Outpost in the tests: the part that runs in the sandboxes and holds an agent.
package main

import (
	"os"
	"path/filepath"

	"github.com/oknormal/cloudready-outpost/internal/bridge"
	"github.com/oknormal/cloudready-outpost/internal/browser"
	"github.com/oknormal/cloudready-outpost/internal/docker"
	"github.com/oknormal/cloudready-outpost/internal/hold"
	"github.com/oknormal/cloudready-outpost/internal/sandbox"
)

func main() {
	sandbox.Hook()
	docker.Hook()
	browser.Hook()
	hold.Hook()
	bridge.Hook()
	if len(os.Args) == 2 && os.Args[1] == "status" && os.Getenv("OUTPOST_TRIAL_STATUS") == "1" {
		home := os.Getenv("OUTPOST_HOME")
		if entries, err := os.ReadDir(home); filepath.IsAbs(home) && err == nil && len(entries) == 0 {
			return
		}
	}
	os.Exit(2)
}
