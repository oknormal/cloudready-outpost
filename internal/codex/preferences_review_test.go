package codex

import (
	"github.com/oknormal/cloudready-outpost/internal/acp"
	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/keep"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"testing"
)

func TestSuggestionsExcludeHiddenInvalidAndBlockedAliases(t *testing.T) {
	policy := &protocol.Policy{Blocks: []protocol.ModelBlock{{Kind: "exact", ID: "provider/alias"}}}
	w := &way{Session: &acp.Session{Agent: &keep.Agent{Job: agents.Job{Policy: policy}}}}
	model := func(id string) availableModel {
		return availableModel{ID: id, Model: id, Efforts: []struct {
			Effort string `json:"reasoningEffort"`
		}{{"low"}}}
	}
	allowed, blocked, hidden, invalid := model("allowed"), model("canonical"), model("hidden"), model("!invalid")
	hidden.Hidden = true
	alias := model("alias")
	alias.Model = "canonical"
	all := []availableModel{allowed, blocked, hidden, invalid, alias}
	if !w.suggestion(allowed, all) {
		t.Fatal("allowed suggestion missing")
	}
	for _, m := range all[1:] {
		if w.suggestion(m, all) {
			t.Fatal("unsafe suggestion", m.ID)
		}
	}
}
