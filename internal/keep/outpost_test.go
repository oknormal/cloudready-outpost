package keep

import (
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

func TestChangesOutpostWithUnresolvedPath(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses POSIX paths")
	}
	p := &asker{may: settings.Defaults()}
	a := decides(t, p)
	a.Box = nil
	a.Job.Settings.Permissions.Commands = protocol.Allow
	p.may.Permissions.Commands = protocol.Allow
	self := filepath.Join(t.TempDir(), "outpost")
	put(t, self, "outpost")
	a.Keeper.Self = self
	put(t, filepath.Join(a.Job.Folder, "outpost"), "other")

	for _, command := range []string{
		"~/bin/outpost websites --add example.com",
		"$DIR/outpost stop",
		self + " limit 50",
	} {
		if v := a.Command(t.Context(), Bash, command, false); v.Allow || !strings.Contains(v.Why, "Only the person changes Outpost") {
			t.Errorf("%s: got %+v, want denied", command, v)
		}
	}
	for _, command := range []string{
		"~/bin/outpost permissions",
		"./outpost run",
	} {
		if v := a.Command(t.Context(), Bash, command, false); !v.Allow {
			t.Errorf("%s: got %+v, want allowed", command, v)
		}
	}
}
