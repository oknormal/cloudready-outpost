package claude

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/fake"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

// settled is the host of an agent of the person, which can propose settings.
type settled struct {
	*host
	wants []settings.Wanted
	came  chan string
}

func (s *settled) Settings() (string, error) { return "push-main: ask", nil }
func (s *settled) Propose(all []settings.Wanted) (string, error) {
	s.wants = all
	return "proposal_x", nil
}
func (s *settled) Wait(context.Context, string) (string, bool, error) {
	return "The person changed it", false, nil
}
func (s *settled) Proposed() string {
	select {
	case said := <-s.came:
		return said
	default:
		return ""
	}
}

func TestClaudeProposesSettings(t *testing.T) {
	both(t, func(t *testing.T, boxed bool) {
		r := computer(t, boxed)
		s := &settled{host: r.host}
		r.as = s
		r.start()
		if said, ok := r.tool("settings", map[string]any{}); !ok || said != "push-main: ask" {
			t.Error(said)
		}
		if said, ok := r.tool("propose_settings", map[string]any{"setting": "push-main", "value": "allow"}); !ok || said != "The person changed it" || !slices.Equal(s.wants, []settings.Wanted{{Setting: "push-main", Value: "allow"}}) {
			t.Error(said, s.wants)
		}
		if may := r.may("mcp__outpost__propose_settings", map[string]any{"setting": "push-main"}); !strings.Contains(may, "this tool takes") {
			t.Error(may)
		}
		if asked := r.questions(); len(asked) != 0 { // the person is asked about the change, and not whether it can be proposed
			t.Error(asked)
		}
	})
}

func TestWhatCameOfAProposalIsBeforeTheNextMessage(t *testing.T) {
	r := computer(t, false)
	s := &settled{host: r.host, came: make(chan string, 1)}
	r.as = s
	cloud := fake.NewChat(t)
	cloud.EnableTurns()
	r.runner.Version = "test"
	r.write(".claude/version", "2.1.358 (Claude Code)")
	r.job.Address = cloud.Address("FIRSTKEY")
	r.host.base = cloud.URL
	r.start()
	heard := func(text string) string {
		t.Helper()
		r.eventually(text, func() bool { return strings.Contains(r.file("heard"), text) })
		return r.file("heard")
	}
	cloud.Say("First prompt")
	if heard("First prompt"); strings.Contains(r.file("heard"), "your proposal") {
		t.Error(r.file("heard"))
	}
	r.says(map[string]any{"type": "result", "subtype": "success", "terminal_reason": "completed", "result": "Done"})
	s.came <- "The person changed it"
	cloud.Say("Second prompt")
	if said := heard("Second prompt"); strings.Count(said, "The person changed it") != 1 || strings.Index(said, "The person changed it") > strings.Index(said, "Second prompt") {
		t.Error(said)
	}
}
