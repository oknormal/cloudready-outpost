package acp

import (
	"encoding/json/v2"
	"testing"
)

func TestACPInventoryCapturesOptionsAndModelsFallback(t *testing.T) {
	var options []discoveryOption
	if err := json.Unmarshal([]byte(`[{"id":"model","category":"model","currentValue":"vendor/model-1","options":[{"value":"vendor/model-1","name":"Model one"},{"value":"vendor/model-2","name":"Model two"}]},{"id":"thought_level","category":"thought_level","currentValue":"medium","options":[{"value":"low","name":"Low"},{"value":"high","name":"High"}]}]`), &options); err != nil {
		t.Fatal(err)
	}
	got := acpInventory(options, sessionModels{})
	if len(got.Models) != 2 || got.Models[0].ID != "vendor/model-1" || got.Models[0].Name != "Model one" {
		t.Fatalf("wrong models: %+v", got.Models)
	}
	if got.ManualModel || got.ManualEffort || got.ModelReason != "" || got.EffortReason != "" || len(got.Models[0].Efforts) != 2 || len(got.Models[1].Efforts) != 2 {
		t.Fatalf("unexpected inventory metadata: %+v", got)
	}
	if err := got.Check(); err != nil {
		t.Fatalf("inventory failed check: %v", err)
	}

	var fallback sessionModels
	if err := json.Unmarshal([]byte(`{"currentModelId":"vendor/m1","availableModels":[{"modelId":"vendor/m1","name":"M1"}]}`), &fallback); err != nil {
		t.Fatal(err)
	}
	fromModels := acpInventory(nil, fallback)
	if len(fromModels.Models) != 1 || fromModels.Models[0].ID != "vendor/m1" || fromModels.ModelReason != "" || fromModels.EffortReason == "" {
		t.Fatalf("unexpected models fallback: %+v", fromModels)
	}

	empty := acpInventory(nil, sessionModels{})
	if len(empty.Models) != 0 || empty.ModelReason == "" || empty.EffortReason == "" {
		t.Fatal("missing reasons for empty inventory")
	}
}
