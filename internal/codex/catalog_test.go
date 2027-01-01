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

func TestAstraAndSolMetadata(t *testing.T) {
	for _, family := range []string{"astra", "sol"} {
		major := "gpt-6-" + family
		version := "gpt-6.3-" + family
		newer := "gpt-6.10-" + family
		preview := newer + "-preview"
		entries := catalogOf([]availableModel{{ID: major, Model: major}, {ID: version, Model: version}, {ID: newer, Model: newer}, {ID: preview, Model: preview}, {ID: version, Model: newer}})
		for _, entry := range entries[:4] {
			if entry.Family != "gpt-"+family || entry.Provider != "openai" {
				t.Fatal(entry)
			}
		}
		if entries[0].ReleaseOrder != 0 || entries[1].ReleaseOrder == 0 || entries[2].ReleaseOrder <= entries[1].ReleaseOrder || entries[3].Stability != agents.Preview || entries[4].ReleaseOrder != 0 {
			t.Fatal(entries)
		}
	}
}

func TestMajorNamesArePinOnly(t *testing.T) {
	for _, suffix := range []string{"astra", "sol"} {
		major, stable := "gpt-6-"+suffix, "gpt-6.3-"+suffix
		all := catalogOf([]availableModel{{ID: major, Model: major}, {ID: stable, Model: stable}})
		model := &protocol.ModelChoice{Provider: "openai", Family: "gpt-" + suffix}
		p := &protocol.Policy{Schema: 2, Providers: map[string]map[protocol.Role]protocol.RoleChoice{"codex": {protocol.ChatRole: {Model: model}}}}
		if _, err := agents.Resolve(p, "codex", protocol.ChatRole, all[:1], nil); err == nil {
			t.Fatal("major-only catalog supplied Latest")
		}
		if got, err := agents.Resolve(p, "codex", protocol.ChatRole, all, nil); err != nil || got.Model.ID != stable {
			t.Fatal(got, err)
		}
		model.ID = major
		if got, err := agents.Resolve(p, "codex", protocol.ChatRole, all, nil); err != nil || got.Model.ID != major {
			t.Fatal(got, err)
		}
	}
}
