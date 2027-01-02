package agents

import (
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/protocol"
)

// Resolve returns the product choice without mutating the policy, and refuses a missing policy.
func TestTheModelOfOneChat(t *testing.T) {
	policy := &protocol.Policy{Roles: protocol.RoleChoices{Chat: protocol.RoleChoice{Model: &protocol.ModelChoice{ID: "usual"}, Effort: "low"}}}
	catalog := []ModelInfo{
		{ID: "usual", Canonical: "usual", Efforts: []string{"low", "high"}},
		{ID: "large", Canonical: "large", Efforts: []string{"high"}},
		{ID: "plain", Canonical: "plain"},
	}
	got, err := Resolve(policy, "claude-code", protocol.ChatRole, catalog)
	if err != nil || got.Model == nil || got.Model.ID != "usual" || got.Effort != "low" {
		t.Fatalf("%+v %q %v, want usual low", got.Model, got.Effort, err)
	}
	if policy.Roles.Chat.Model.ID != "usual" || policy.Roles.Chat.Effort != "low" {
		t.Errorf("the choice of the product is different now: %+v", policy.Roles.Chat)
	}
	if _, err := Resolve(nil, "claude-code", protocol.ChatRole, catalog); err == nil {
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
	if got, err := Resolve(latest, "x", protocol.ChatRole, []ModelInfo{release("one", 3), release("two", 3), release("new", 4)}); err != nil || got.Model.ID != "new" {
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
		if got, err := Resolve(c.policy, "x", protocol.ChatRole, c.catalog); err == nil {
			t.Errorf("%s: %+v", name, got.Model)
		}
	}
}
