package agents

import (
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"strings"
	"testing"
)

func TestReleaseSelection(t *testing.T) {
	p := &protocol.Policy{Roles: protocol.RoleChoices{Chat: protocol.RoleChoice{Model: &protocol.ModelChoice{Tier: "flagship"}, Effort: "low"}}, Blocks: []protocol.ModelBlock{{Kind: "family", ID: "blocked-v2"}}}
	release := func(id string, order int64) ModelInfo {
		return ModelInfo{ID: id, Canonical: id, Efforts: []string{"low"}, Tier: "flagship", Stability: Stable, ReleaseOrder: order}
	}
	fresh, old := release("aaa", 20), release("zzz", 8)
	preview, other := release("preview", 40), release("mid", 90)
	preview.Stability, other.Tier = Preview, "mid-size"
	catalog := []ModelInfo{preview, release("vendor/blocked-v2-test", 70), fresh, old, other}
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
	got, err = resolve([]ModelInfo{release("blocked-v20", 200)})
	if err != nil || got.Model.ID != "blocked-v20" {
		t.Fatal("blocked unrelated family")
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

func TestExactPolicyBindings(t *testing.T) {
	p := &protocol.Policy{Roles: protocol.RoleChoices{Execution: protocol.RoleChoice{Model: &protocol.ModelChoice{ID: "chosen"}, Effort: "medium"}}, Providers: map[string]map[protocol.Role]protocol.RoleChoice{"another": {protocol.ExecutionRole: {Effort: "high"}}}, Blocks: []protocol.ModelBlock{{Kind: "family", ID: "blocked"}}}
	exact := ModelInfo{ID: "chosen", Canonical: "chosen", Efforts: []string{"medium", "high"}}
	resolve := func(all ...ModelInfo) (protocol.RoleChoice, error) {
		return Resolve(p, "another", protocol.ExecutionRole, all, nil)
	}
	got, err := resolve(exact)
	if err != nil || got.Effort != "high" || got.Model.ID != "chosen" {
		t.Fatalf("inherited override %v %v", got, err)
	}
	if _, err := resolve(); err == nil {
		t.Fatal("accepted absent exact model")
	}
	alias := exact
	alias.Canonical = "provider/blocked-new"
	if _, err := resolve(alias); err == nil || !strings.Contains(err.Error(), "blocked") {
		t.Fatal("alias escaped block")
	}
	alias.Canonical = "unknown"
	if _, err := resolve(exact, alias); err == nil {
		t.Fatal("accepted conflicting aliases")
	}
	exact.Family = "blocked"
	if _, err := resolve(exact); err == nil {
		t.Fatal("ignored provider family")
	}
	refine := &protocol.RoleChoice{Model: &protocol.ModelChoice{ID: "blocked-new"}}
	if _, err := Resolve(p, "other", protocol.ExecutionRole, []ModelInfo{exact}, refine); err == nil || !strings.Contains(err.Error(), "blocked") {
		t.Fatal("refinement bypassed a block")
	}
}

func TestBlocksFollowAliasesInBothDirections(t *testing.T) {
	catalog := []ModelInfo{{ID: "vendor/alias", Canonical: "vendor/canonical", Efforts: []string{"low"}}, {ID: "canonical", Canonical: "canonical", Efforts: []string{"low"}}, {ID: "second-alias", Canonical: "alias", Efforts: []string{"low"}}}
	for _, block := range []string{"alias", "vendor/alias", "canonical", "vendor/canonical", "second-alias"} {
		p := &protocol.Policy{Roles: protocol.RoleChoices{Chat: protocol.RoleChoice{Model: &protocol.ModelChoice{ID: "canonical"}, Effort: "low"}}, Blocks: []protocol.ModelBlock{{Kind: "exact", ID: block}}}
		if _, err := Resolve(p, "codex", protocol.ChatRole, catalog, nil); err == nil || !strings.Contains(strings.ToLower(err.Error()), "blocked") {
			t.Fatal("alias escaped block", block, err)
		}
	}
	p := &protocol.Policy{Blocks: []protocol.ModelBlock{{Kind: "exact", ID: "different"}}}
	if BlockedModel(p, catalog[1], catalog) {
		t.Fatal("unrelated alias blocked")
	}
}
