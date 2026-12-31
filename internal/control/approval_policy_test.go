package control_test

import (
	"context"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/ask"
	"github.com/oknormal/cloudready-outpost/internal/fake"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
)

func approvalPolicy(revision int64, model string) *protocol.Policy {
	c := protocol.RoleChoice{Model: &protocol.ModelChoice{ID: model}, Effort: "low"}
	return &protocol.Policy{Revision: revision, Roles: protocol.RoleChoices{Chat: c, Planning: c, Execution: c}, Providers: map[string]map[protocol.Role]protocol.RoleChoice{}, Blocks: []protocol.ModelBlock{}}
}

func TestDelayedApprovalReadsPolicySavedWhileWaiting(t *testing.T) {
	for _, change := range []string{"pin", "block", "first save"} {
		t.Run(change, func(t *testing.T) {
			r := set(t, waiting)
			r.server.Connected(1)
			read := make(chan *protocol.Policy, 1)
			r.runner.Before(func(ctx context.Context, job agents.Job) error {
				p, err := job.Refresh(ctx)
				read <- p
				return err
			})
			m := start(1)
			if change != "first save" {
				m.Policy = approvalPolicy(1, "original-model")
			}
			r.server.Send(m)
			fake.Eventually(t, "local approval", func() bool { return r.person.Open() == 1 })
			// Another editor saves while this start is still awaiting approval.
			saved := approvalPolicy(2, "new-model")
			if change == "block" {
				saved.Blocks = []protocol.ModelBlock{{Kind: "exact", ID: "original-model"}}
			}
			r.person.Answers <- ask.Yes
			fake.Eventually(t, "fresh policy request before provider launch", func() bool {
				select {
				case p := <-read:
					t.Fatalf("provider used the original snapshot: %+v", p)
				default:
				}
				for _, message := range r.server.Got() {
					if refresh, ok := message.(protocol.Refresh); ok && refresh.Start == m.Start {
						r.server.Send(protocol.Refreshed{Start: m.Start, Request: refresh.Request, Policy: saved})
						return true
					}
				}
				return false
			})
			if p := <-read; p == nil || p.Revision != saved.Revision || p.Roles.Chat.Model.ID != "new-model" || change == "block" && !p.Blocked("original-model") {
				t.Fatalf("provider missed the latest save: %+v", p)
			}
			r.runner.Agent(t, 1)
		})
	}
}

func TestImmediateStartKeepsInitialPolicySnapshot(t *testing.T) {
	r := set(t, nil)
	r.server.Connected(1)
	read := make(chan *protocol.Policy, 1)
	r.runner.Before(func(ctx context.Context, job agents.Job) error {
		p, err := job.Refresh(ctx)
		read <- p
		return err
	})
	m := start(1)
	m.Policy = approvalPolicy(1, "original-model")
	r.server.Send(m)
	r.runner.Agent(t, 1)
	if p := <-read; p == nil || p.Revision != 1 {
		t.Fatalf("immediate start lost its snapshot: %+v", p)
	}
	for _, message := range r.server.Got() {
		if _, ok := message.(protocol.Refresh); ok {
			t.Fatal("immediate start unnecessarily refreshed")
		}
	}
}

func TestDelayedApprovalKeepsLegacyDefaultStarts(t *testing.T) {
	r := set(t, waiting)
	r.server.Connected(1)
	r.server.Speaks(protocol.Naming)
	r.server.Drop()
	r.server.Connected(2)
	read := make(chan *protocol.Policy, 1)
	r.runner.Before(func(ctx context.Context, job agents.Job) error {
		p, err := job.Refresh(ctx)
		read <- p
		return err
	})
	r.server.Send(start(1))
	fake.Eventually(t, "local approval", func() bool { return r.person.Open() == 1 })
	r.person.Answers <- ask.Yes
	r.runner.Agent(t, 1)
	if p := <-read; p != nil {
		t.Fatal("legacy default gained a policy")
	}
	for _, message := range r.server.Got() {
		if _, ok := message.(protocol.Refresh); ok {
			t.Fatal("legacy approval attempted an unsupported refresh")
		}
	}
}
