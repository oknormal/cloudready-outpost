package keep

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/oknormal/cloudready-outpost/internal/commands"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

// changesOutpost says whether a command in this folder changes this Outpost. It goes by the program, so that people can work on the code of Outpost itself.
//
// Only for an agent without the sandbox, which closes the settings. There it is no lock, but it holds one that looks for a way around a no.
func (a *Agent) changesOutpost(f commands.Found, folder string) bool {
	if a.Box != nil || len(f.Outposts) == 0 {
		return false
	}
	self, err := a.Keeper.self()
	if err != nil {
		return true
	}
	own, err := os.Stat(self)
	return err != nil || slices.ContainsFunc(f.Outposts, func(started string) bool {
		if strings.ContainsAny(started, "\uE000\uE001") { // unknown/named placeholders from commands
			return true
		}
		at := settings.Typed(folder, started)
		if started == filepath.Base(started) { // the shell of the agent can find it also where this program doesn't
			if at, err = exec.LookPath(started); err != nil {
				return true
			}
		}
		one, err := os.Stat(at)
		return err == nil && os.SameFile(own, one)
	})
}
