package agents

import (
	"strings"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/protocol"
)

func TestReleaseSelection(t *testing.T) {
	p := &protocol.Policy{Roles: protocol.RoleChoices{Chat: protocol.RoleChoice{Model: &protocol.ModelChoice{Tier: "flagship"}, Effort: "low"}}, Blocks: []protocol.ModelBlock{{Kind: "family", ID: "blocked-v2"}}}
	release := func(id string, order int64) ModelInfo {
		return ModelInfo{ID: id, Canonical: id, Efforts: []string{"low"}, Tier: "flagship", Stability: Stable, ReleaseOrder: order}
	}
	fresh, old := release("aaa", 20), release("zzz", 8)
	preview, other := release("preview", 40), release("mid", 90)
	preview.Stability, other.Tier = Preview, "mid-size"
	catalog := []ModelInfo{preview, fresh, old, other}
	resolve := func(all []ModelInfo) (protocol.RoleChoice, error) {
		return Resolve(p, "new", protocol.ChatRole, all, nil)
	}
	got, err := resolve(catalog)
	if err != nil || got.Model.ID != fresh.ID {
		t.Fatalf("latest %v, %v", got.Model, err)
	}
	if p.Roles.Chat.Model.Tier != "flagship" || p.Roles.Chat.Model.ID != "" {
		t.Fatal("rewrote policy")
	}
	got, err = resolve(append(catalog, release("brand-new-unseen", 100)))
	if err != nil || got.Model.ID != "brand-new-unseen" {
		t.Fatal("did not discover new release")
	}
	// Legacy blocks do not reject models.
	got, err = resolve([]ModelInfo{release("vendor/blocked-v2-test", 70)})
	if err != nil || got.Model.ID != "vendor/blocked-v2-test" {
		t.Fatalf("legacy block rejected startup model: %v, %v", got, err)
	}
	for _, model := range []ModelInfo{{ID: "x", Canonical: "x"}, release("other", 20), release("unknown", 0), {ID: "a", Canonical: "b", Tier: "flagship", Stability: Stable, ReleaseOrder: 22}, {ID: "unknown", Canonical: "unknown", Tier: "flagship", Stability: Unknown, ReleaseOrder: 22}} {
		if _, err := resolve([]ModelInfo{old, fresh, model}); err == nil {
			t.Fatalf("accepted ambiguous metadata %+v", model)
		}
	}
	fresh.Efforts = []string{"high"}
	if _, err := resolve([]ModelInfo{old, fresh}); err == nil || !strings.Contains(err.Error(), "effort") {
		t.Fatal("fell back to an older effort")
	}
}

func TestExactChatStartupAndNonChatRolesIgnored(t *testing.T) {
	p := &protocol.Policy{
		Roles: protocol.RoleChoices{
			Chat:      protocol.RoleChoice{Model: &protocol.ModelChoice{ID: "chosen"}, Effort: "medium"},
			Planning:  protocol.RoleChoice{Model: &protocol.ModelChoice{ID: "plan-only"}, Effort: "high"},
			Execution: protocol.RoleChoice{Model: &protocol.ModelChoice{ID: "exec-only"}, Effort: "high"},
		},
		Providers: map[string]map[protocol.Role]protocol.RoleChoice{"another": {protocol.ChatRole: {Effort: "high"}}},
		Blocks:    []protocol.ModelBlock{{Kind: "family", ID: "chosen"}},
	}
	exact := ModelInfo{ID: "chosen", Canonical: "chosen", Efforts: []string{"medium", "high"}}
	got, err := Resolve(p, "another", protocol.ChatRole, []ModelInfo{exact}, nil)
	if err != nil || got.Effort != "high" || got.Model.ID != "chosen" {
		t.Fatalf("chat startup choice %v %v", got, err)
	}
	if _, err := Resolve(p, "another", protocol.ChatRole, nil, nil); err == nil {
		t.Fatal("accepted absent exact model")
	}
	// Non-chat roles are not enforced at launch.
	for _, role := range []protocol.Role{protocol.PlanningRole, protocol.ExecutionRole} {
		got, err := Resolve(p, "another", role, nil, nil)
		if err != nil || got.Model != nil || got.Effort != "" {
			t.Fatalf("non-chat role %s was enforced: %+v %v", role, got, err)
		}
	}
}
