package view

import (
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/control"
	"github.com/oknormal/cloudready-outpost/internal/known"
	"github.com/oknormal/cloudready-outpost/internal/settings"
	"github.com/oknormal/cloudready-outpost/internal/window"
)

func TestProviderRowsAndRefresh(t *testing.T) {
	agy := settings.Kind{ID: "antigravity", Name: "Antigravity CLI", Way: settings.WayACP, Command: []string{"agy", "acp"}}
	gemini := settings.Kind{ID: "gemini", Name: "Gemini CLI", Way: settings.WayACP, Command: []string{"gemini", "--acp"}}
	s := control.State{Found: []settings.Kind{agy, gemini}, Finding: true, FoundStatus: "Refresh complete. No changes."}
	got := agentsOf(s)
	if !got.Refreshing || got.RefreshNote != s.FoundStatus || len(got.Off) != 2 || got.Off[0].Icon != "antigravity" || got.Off[0].Warning != "" || got.Off[1].Warning != known.GeminiDesktopNotice {
		t.Fatal(got)
	}
	for _, k := range []settings.Kind{
		{ID: "gemini", Name: "Gemini CLI", Command: []string{"quill", "acp"}},
		{ID: "custom", Name: "Gemini CLI", Command: []string{"quill", "acp"}},
		{ID: "other", Name: "Gemini model", Command: []string{"agy", "acp"}},
	} {
		if got := offered(k, false, false); got.Warning != "" {
			t.Fatal(got)
		}
	}
	// Refresh remains available in the empty state and during an independent trial.
	empty := window.State{}
	if err := empty.Allows(window.Action{Do: window.RefreshAgents}); err != nil {
		t.Fatal(err)
	}
	empty.Settings.Agents.Refreshing = true
	if err := empty.Allows(window.Action{Do: window.RefreshAgents}); err == nil {
		t.Fatal("Refresh should be disabled while scanning")
	}
	empty.Settings.Agents.Refreshing = false
	if err := empty.Allows(window.Action{Do: window.RefreshAgents, ID: "arbitrary"}); err == nil {
		t.Fatal("Refresh accepted a target")
	}
}
