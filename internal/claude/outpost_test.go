package claude

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/protocol"
)

// An agent that hears that it can't push to main must not find the command that allows it.
func TestAgentsDontChangeOutpost(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("it needs links")
	}
	r := computer(t, false)
	r.job.Settings.Permissions.PushMain, r.job.Settings.Permissions.Commands = protocol.Never, protocol.Allow
	link := filepath.Join(r.home, "bin", "outpost")
	if err := os.Symlink(self, link); err != nil {
		t.Fatal(err)
	}
	// One that the agent built, to work on Outpost itself
	r.write("dev/shop/outpost", "another program")
	os.Chmod(filepath.Join(r.folder, "outpost"), 0o755)
	r.start()
	for _, command := range []string{"outpost permissions --push-main allow --restart", "~/bin/outpost websites --add example.com", link + " limit 50", "cd /tmp; outpost uninstall", "../../bin/outpost stop"} {
		if got := r.may("Bash", map[string]any{"command": command}); !strings.Contains(got, "Only the person changes Outpost") {
			t.Errorf("%s: %s", command, got)
		}
	}
	for _, command := range []string{"outpost", "outpost status", "outpost help", "~/bin/outpost permissions", "./outpost run", "./outpost limit 50", "go build -o outpost ./cmd/outpost"} {
		if got := r.may("Bash", map[string]any{"command": command}); got != "yes" {
			t.Errorf("%s: %s", command, got)
		}
	}
}
