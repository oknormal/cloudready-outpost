package agents

import (
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/protocol"
)

// What one chat asks for goes before what the product says, each of the two by itself.
func TestTheModelOfOneChat(t *testing.T) {
	policy := &protocol.Policy{Roles: protocol.RoleChoices{Chat: protocol.RoleChoice{Model: &protocol.ModelChoice{ID: "usual"}, Effort: "low"}}}
	catalog := []ModelInfo{
		{ID: "usual", Canonical: "usual", Efforts: []string{"low", "high"}},
		{ID: "large", Canonical: "large", Efforts: []string{"high"}},
		{ID: "plain", Canonical: "plain"},
	}
	model := func(id string) *protocol.ModelChoice { return &protocol.ModelChoice{ID: id} }
	for _, c := range []struct {
		name          string
		asks          *protocol.RoleChoice
		model, effort string // no model: it is refused
	}{
		{"nothing", nil, "usual", "low"},
		{"an empty wish", &protocol.RoleChoice{}, "usual", "low"},
		{"another effort", &protocol.RoleChoice{Effort: "high"}, "usual", "high"},
		{"both", &protocol.RoleChoice{Model: model("large"), Effort: "high"}, "large", "high"},
		{"a model that can't do the usual effort", &protocol.RoleChoice{Model: model("large")}, "", ""},
		{"a model that doesn't say its efforts", &protocol.RoleChoice{Model: model("plain")}, "plain", "low"},
		{"a model that isn't there", &protocol.RoleChoice{Model: model("gone")}, "", ""},
		{"an effort that isn't there", &protocol.RoleChoice{Effort: "most"}, "", ""},
		{"a model and a tier", &protocol.RoleChoice{Model: &protocol.ModelChoice{ID: "large", Tier: "flagship"}, Effort: "high"}, "", ""},
	} {
		got, err := Resolve(policy, "claude-code", protocol.ChatRole, catalog, c.asks)
		if c.model == "" {
			if err == nil {
				t.Errorf("%s: starts with %+v %q", c.name, got.Model, got.Effort)
			}
			continue
		}
		if err != nil || got.Model == nil || got.Model.ID != c.model || got.Effort != c.effort {
			t.Errorf("%s: %+v %q %v, want %s %s", c.name, got.Model, got.Effort, err, c.model, c.effort)
		}
	}
	if policy.Roles.Chat.Model.ID != "usual" || policy.Roles.Chat.Effort != "low" {
		t.Errorf("the choice of the product is different now: %+v", policy.Roles.Chat)
	}
	if _, err := Resolve(nil, "claude-code", protocol.ChatRole, catalog, nil); err == nil {
		t.Error("starts without a choice of the product")
	}
}

// Two of the same age, or one that is listed twice, is no answer to which one is the latest.
func TestNoModelIsGuessed(t *testing.T) {
	release := func(id string, order int64) ModelInfo {
		return ModelInfo{ID: id, Canonical: id, Tier: "flagship", Stability: Stable, ReleaseOrder: order}
	}
	latest := &protocol.Policy{Roles: protocol.RoleChoices{Chat: protocol.RoleChoice{Model: &protocol.ModelChoice{Tier: "flagship"}}}}
	exact := &protocol.Policy{Roles: protocol.RoleChoices{Chat: protocol.RoleChoice{Model: &protocol.ModelChoice{ID: "one"}}}}
	if got, err := Resolve(latest, "x", protocol.ChatRole, []ModelInfo{release("one", 3), release("two", 3), release("new", 4)}, nil); err != nil || got.Model.ID != "new" {
		t.Errorf("the newest after two of the same age: %+v %v", got.Model, err)
	}
	for name, c := range map[string]struct {
		policy  *protocol.Policy
		catalog []ModelInfo
	}{
		"two of the same age":        {latest, []ModelInfo{release("old", 1), release("one", 3), release("two", 3)}},
		"none of the tier":           {latest, []ModelInfo{{ID: "one", Canonical: "one", Tier: "small", Stability: Stable, ReleaseOrder: 3}}},
		"listed twice":               {exact, []ModelInfo{release("one", 3), release("one", 3)}},
		"a name for another one":     {exact, []ModelInfo{{ID: "one", Canonical: "two"}}},
		"the newest is listed twice": {latest, []ModelInfo{release("one", 3), release("one", 3)}},
		"nothing":                    {latest, nil},
	} {
		if got, err := Resolve(c.policy, "x", protocol.ChatRole, c.catalog, nil); err == nil {
			t.Errorf("%s: %+v", name, got.Model)
		}
	}
}
