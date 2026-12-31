package page_test

import (
	"os/exec"
	"testing"
)

func TestProductSettings(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node is needed to exercise product settings navigation")
	}
	if output, err := exec.CommandContext(t.Context(), node, "testdata/products.mjs").CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, output)
	}
}
