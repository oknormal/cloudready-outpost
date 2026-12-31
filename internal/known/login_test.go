package known

import (
	"slices"
	"strings"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

func TestHeadlessLogin(t *testing.T) {
	for _, a := range Agents {
		if a.ID == "gemini" { // covered by its own login tests
			continue
		}
		t.Run(a.ID, func(t *testing.T) {
			command := append([]string{"/some/full/path/" + a.Programs[0]}, a.Args...)
			before := slices.Clone(command)
			k := settings.Kind{ID: "renamed", Command: command}
			got := HowToLogIn(k)
			if !strings.Contains(got, "Outpost machine") || !strings.Contains(got, "terminal") {
				t.Fatalf("missing setup location: %s", got)
			}
			if !strings.Contains(got, "another device") && !strings.Contains(got, "API key") && !strings.Contains(got, "API-key") {
				t.Errorf("no headless method: %s", got)
			}
			if strings.Contains(got, settings.Line(command)) || !slices.Equal(command, before) {
				t.Errorf("setup reused or changed the runtime command: %s, %v", got, command)
			}
		})
	}
	for _, k := range []settings.Kind{
		{ID: protocol.ClaudeCode},
		{Command: []string{"/custom/quill", "serve", "--acp"}},
		{Command: []string{"npx", "@openai/codex@latest", "app-server"}},
		{Command: []string{"npx", "@agentclientprotocol/codex-acp"}},
	} {
		got := HowToLogIn(k)
		if !strings.Contains(got, "Outpost machine") || !strings.Contains(got, "another device") && !strings.Contains(got, "headless") {
			t.Errorf("%+v: %s", k, got)
		}
	}
	if got := HowToLogIn(settings.Kind{ID: protocol.ClaudeCode}); !strings.Contains(got, "claude auth login") || !strings.Contains(got, "paste the returned code") {
		t.Error(got)
	}
	for _, program := range []string{"codex", "codex-acp"} {
		if got := HowToLogIn(settings.Kind{Command: []string{program}}); !strings.Contains(got, "codex login --device-auth") || !strings.Contains(got, "must be enabled") {
			t.Error(got)
		}
	}
	if got := HowToLogIn(settings.Kind{Command: []string{"/custom/quill", "acp"}}); !strings.Contains(got, "not a login command") || !strings.Contains(got, "stop and report") {
		t.Error(got)
	}
}
