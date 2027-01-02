package acp

import (
	"strings"
	"testing"
)

func TestAnAgentProposesSettings(t *testing.T) {
	both(t, func(t *testing.T, boxed bool) {
		r := computer(t, boxed)
		s := r.Settled()
		r.start()
		r.Say("quill tools outpost")
		if said := r.answers("pull_request"); !strings.Contains(said, "propose_settings") {
			t.Error(said)
		}
		s.Proposes()
	})
}
