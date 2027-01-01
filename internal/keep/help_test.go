package keep

import (
	"encoding/json/jsontext"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

func TestAskAgentRejectsRemovedManagedLeaderAndRoleFields(t *testing.T) {
	folder := Resolved(t.TempDir())
	a := &Agent{
		Job:     agents.Job{Policy: &protocol.Policy{Schema: 2}, Role: protocol.ChatRole, Folder: folder},
		Project: NewProject(folder),
	}
	for _, raw := range []string{
		`{"agent":"codex","prompt":"work","role":"planning"}`,
		`{"agent":"codex","prompt":"work","model":"chosen"}`,
		`{"agent":"codex","prompt":"work","effort":"high"}`,
		`{"agent":"codex","prompt":"work","lead":"workstream_one"}`,
		`{"stop_leader":"workstream_one"}`,
	} {
		if _, err := a.wantedHelp(jsontext.Value(raw)); err == nil {
			t.Fatalf("accepted removed field in %s", raw)
		}
	}
	w, err := a.wantedHelp(jsontext.Value(`{"agent":"codex","prompt":"Review this diff"}`))
	if err != nil || w.Agent != "codex" || w.Prompt != "Review this diff" || w.Folder != folder {
		t.Fatalf("simple cross-agent call failed: %+v %v", w, err)
	}
	tool := askTool([]settings.Kind{{ID: "codex", Name: "Codex"}})
	for _, removed := range []string{"role", "model", "effort", "lead", "stop_leader"} {
		if tool.Input.Properties[removed].Type != "" {
			t.Fatalf("schema retained removed property %q", removed)
		}
	}
}
