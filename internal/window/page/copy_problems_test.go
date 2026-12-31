package page_test

import (
	"os/exec"
	"testing"
)

func TestCopyProblems(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node is needed to exercise the page clipboard behavior")
	}
	if output, err := exec.Command(node, "testdata/copy-problems.cjs").CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, output)
	}
}
