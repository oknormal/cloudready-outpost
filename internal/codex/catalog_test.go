package codex

import (
	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"testing"
)

func TestReleaseIdentification(t *testing.T) {
	family, old := codexRelease("gpt-6.9-codex")
	newerFamily, newer := codexRelease("gpt-6.10-codex")
	if family != "gpt-codex" || family != newerFamily || newer <= old {
		t.Fatal("numeric release ordering failed")
	}
	for _, id := range []string{"gpt-6.10-codex-preview", "gpt-6.10-unknown", "gpt-codex", "alias", "gpt-6.10.1"} {
		if family, order := codexRelease(id); family != "" || order != 0 {
			t.Fatalf("accepted ambiguous ID %q", id)
		}
	}
}

func TestAmbiguousReleaseBlocksLatest(t *testing.T) {
	p := &protocol.Policy{Schema: 2, Roles: protocol.RoleChoices{}, Providers: map[string]map[protocol.Role]protocol.RoleChoice{"codex": {protocol.ChatRole: {Model: &protocol.ModelChoice{Family: "gpt-codex"}, Effort: "low"}}}, Blocks: []protocol.ModelBlock{}}
	model := func(id string) availableModel {
		return availableModel{ID: id, Model: id, Efforts: []struct {
			Effort string `json:"reasoningEffort"`
		}{{"low"}}}
	}
	all := []availableModel{model("gpt-6.9-codex"), model("gpt-6.10-codex"), model("gpt-6.11-codex-preview")}
	hidden := model("gpt-6.13-codex")
	hidden.Hidden = true
	all = append(all, hidden)
	c, err := agents.Resolve(p, "codex", protocol.ChatRole, catalogOf(all), nil)
	if err != nil || c.Model.ID != "gpt-6.10-codex" {
		t.Fatalf("latest: %+v, %v", c, err)
	}
	all = append(all, model("gpt-6.12-codex-special"))
	if _, err = agents.Resolve(p, "codex", protocol.ChatRole, catalogOf(all), nil); err == nil {
		t.Fatal("unknown suffix must require a pin")
	}
}
