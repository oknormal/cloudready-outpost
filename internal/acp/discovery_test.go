package acp

import (
	"encoding/json/v2"
	"testing"
)

func TestACPInventoryDoesNotInventVerification(t *testing.T) {
	var options []discoveryOption
	if err := json.Unmarshal([]byte(`[{"category":"model","currentValue":"vendor/model-1","options":[{"value":"vendor/model-1","name":"Model one"}]},{"category":"thought_level","options":[{"value":"high","name":"High"}]}]`), &options); err != nil {
		t.Fatal(err)
	}
	got := acpInventory(options)
	if len(got.Models) != 1 || got.Models[0].ID != "vendor/model-1" || got.Models[0].Name != "Model one" {
		t.Fatalf("wrong models: %+v", got.Models)
	}
	if got.ManualModel || got.ManualEffort || got.ModelReason == "" || got.EffortReason == "" || len(got.Models[0].Efforts) != 1 || got.Models[0].Efforts[0] != "high" {
		t.Fatal("claimed unverified runtime controls")
	}
	empty := acpInventory(nil)
	if len(empty.Models) != 0 || empty.ModelReason == "" || empty.EffortReason == "" {
		t.Fatal("missing unsupported reasons")
	}
}
