package control

import (
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"testing"
)

func TestFailedHelperEvidenceIsPreserved(t *testing.T) {
	for _, state := range []string{"failed", "unsupported", "mismatched"} {
		m := protocol.Runtime{Run: "worker", State: state, Detail: "specific provider evidence", Model: "observed", RequestedModel: "requested"}
		if got := finishedHelper(m, true); got.State != m.State || got.Detail != m.Detail || got.Model != m.Model || got.RequestedModel != m.RequestedModel {
			t.Fatal("failure evidence overwritten", got)
		}
	}
	if got := finishedHelper(protocol.Runtime{State: "verified"}, true); got.State != "failed" {
		t.Fatal(got)
	}
}
