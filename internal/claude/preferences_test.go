package claude

import (
	"os"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
)

func TestPreferencesCannotBecomeLegacyClaudeArguments(t *testing.T) {
	for _, managed := range []bool{true, false} {
		for _, helper := range []string{"", "helper"} {
			dir := t.TempDir()
			args, err := arguments(agents.Job{Policy: &protocol.Policy{Revision: 1}, Helps: helper}, dir, "", "", managed)
			if err == nil || args != nil {
				t.Fatal("a constrained session received unverified arguments")
			}
			if files, err := os.ReadDir(dir); err != nil || len(files) != 0 {
				t.Fatal("files written before the policy was checked", err)
			}
		}
	}
}
