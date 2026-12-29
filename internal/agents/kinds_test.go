package agents

import (
	"runtime"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

// The table of what holds a permission for an agent that Outpost has no code for. `asks` says that its own question is all that does.
func TestKeeps(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("added agents only run on Linux yet")
	}
	const starts, asks = true, false
	for _, c := range []struct {
		of               protocol.Asked
		is               protocol.Permission
		sandboxed, alone bool
	}{
		{protocol.AskedEdit, protocol.Never, starts, asks},
		{protocol.AskedEdit, protocol.Ask, asks, asks},
		{protocol.AskedCommands, protocol.Ask, starts, asks},
		{protocol.AskedCommands, protocol.Never, asks, asks},
		{protocol.AskedCommit, protocol.Ask, starts, asks},
		{protocol.AskedCommit, protocol.Never, starts, asks},
		{protocol.AskedPullRequest, protocol.Ask, starts, asks},
		{protocol.AskedPullRequest, protocol.Never, starts, asks},
		{protocol.AskedPushMain, protocol.Ask, starts, asks},
		{protocol.AskedPushMain, protocol.Never, starts, asks},
		{protocol.AskedDeploy, protocol.Ask, starts, asks},
		{protocol.AskedDeploy, protocol.Never, starts, asks},
	} {
		s := settings.Defaults()
		p := &s.Permissions
		all := map[protocol.Asked]*protocol.Permission{protocol.AskedEdit: &p.Edit, protocol.AskedCommands: &p.Commands, protocol.AskedCommit: &p.Commit,
			protocol.AskedPullRequest: &p.PullRequest, protocol.AskedPushMain: &p.PushMain, protocol.AskedDeploy: &p.Deploy}
		for _, one := range all {
			*one = protocol.Allow
		}
		for _, can := range []protocol.Could{protocol.Does, protocol.Doesnt, protocol.Untried} {
			kind := settings.Kind{ID: "quill", Name: "Quill", Way: settings.WayACP, Can: protocol.Can{Asks: can}}
			for sandbox, holds := range map[protocol.Sandbox]bool{protocol.SandboxOn: c.sandboxed, protocol.SandboxOff: c.alone, protocol.SandboxNone: c.alone} {
				*all[c.of] = protocol.Allow
				if f := Keeps(kind, s, sandbox, ""); f != nil {
					t.Errorf("all is allowed, sandbox %s, asks %s: %v", sandbox, can, f)
				}
				*all[c.of] = c.is
				f := Keeps(kind, s, sandbox, "")
				if (f == nil) != (holds || can == protocol.Does) || f != nil && (f.Reason != protocol.CantKeep || f.Permission != c.of) {
					t.Errorf("%s is %s, sandbox %s, asks %s: %v", c.of, c.is, sandbox, can, f)
				}
				if f := Keeps(settings.Kind{ID: protocol.ClaudeCode, Way: settings.WayOwn}, s, sandbox, ""); f != nil {
					t.Error(f)
				}
				if f := Keeps(kind, s, sandbox, "Nora"); sandbox != protocol.SandboxOn && (f == nil || f.Reason != protocol.NoSandbox) {
					t.Errorf("one of somebody else starts without the sandbox: %v", f)
				}
			}
		}
	}
}
