package view

import (
	"strings"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/control"
	"github.com/oknormal/cloudready-outpost/internal/known"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

func TestHeadlessLoginSurfaces(t *testing.T) {
	for _, k := range []settings.Kind{
		{ID: protocol.ClaudeCode, Name: "Claude Code", Way: settings.WayOwn, On: true},
		{ID: "mine", Name: "My Codex", Command: []string{"/full/path/codex", "app-server"}, On: true},
		{ID: "custom", Name: "Quill", Command: []string{"/full/path/quill", "serve", "--acp"}, On: true},
	} {
		t.Run(k.ID, func(t *testing.T) {
			s := control.State{Have: []settings.Kind{k}, Kinds: []protocol.Kind{k.Told(protocol.NeedsLogin)}}
			status, note := KindDoing(k, s) // also used by `outpost agents`
			want := plain(known.HowToLogIn(k))
			if status.Text != "Not logged in" || note != want+"." {
				t.Fatalf("status: %+v, note: %s", status, note)
			}
			page := agentsOf(s)
			command := settings.Line(k.Command)
			if k.ID == protocol.ClaudeCode {
				command = "claude"
				if len(k.Command) != 0 {
					t.Fatal("display must not change Claude discovery")
				}
			}
			if len(page.On) != 1 || page.On[0].Note != note || page.On[0].Command != command {
				t.Errorf("agent settings lost setup or changed command: %+v", page.On)
			}
			q := TestOf(control.Trial{Kind: k, Step: control.LoggedOut, HowToLogIn: known.HowToLogIn(k)}, s)
			if !strings.Contains(strings.Join(q.Texts, " "), want) || q.Exact != "" {
				t.Errorf("login test lost setup or exposed the runtime command: %+v", q)
			}
		})
	}
}
