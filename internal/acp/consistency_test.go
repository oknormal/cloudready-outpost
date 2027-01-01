package acp

import (
	"context"
	"encoding/json/v2"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/fake"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
)

func computerWithFlags(t *testing.T, boxed bool, flags ...string) *try {
	t.Helper()
	r := computer(t, boxed)
	r.job.Kind.Command = append(r.job.Kind.Command, flags...)
	return r
}

func TestACPStartupAppliesConfigOptionsAndReportsRuntime(t *testing.T) {
	r := computerWithFlags(t, false, "--config")
	r.job.Policy = &protocol.Policy{
		Schema:   2,
		Revision: 4,
		Blocks:   []protocol.ModelBlock{{Kind: "exact", ID: "acp-pro"}},
		Providers: map[string]map[protocol.Role]protocol.RoleChoice{
			r.job.Kind.ID: {
				protocol.ChatRole:      {Model: &protocol.ModelChoice{ID: "acp-pro"}, Effort: "high"},
				protocol.ExecutionRole: {Model: &protocol.ModelChoice{ID: "other"}, Effort: "low"},
			},
		},
	}
	reports := make(chan protocol.Runtime, 4)
	r.job.NewRun = func() (string, int64) { return "run_acp_cfg", 1 }
	r.job.Report = func(m protocol.Runtime) { reports <- m }
	r.start()
	select {
	case m := <-reports:
		if m.State != "verified" || m.Model != "acp-pro" || m.Effort != "high" || m.RequestedModel != "acp-pro" || m.RequestedEffort != "high" {
			t.Fatalf("unexpected runtime report: %+v", m)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("missing runtime report", r.logged())
	}
	var args struct {
		Runtime *struct{ Model, Effort string }
	}
	fake.Eventually(t, "CloudReady hears ACP runtime metadata", func() bool {
		args.Runtime = nil
		return json.Unmarshal([]byte(r.ListenArgs()), &args, json.MatchCaseInsensitiveNames(true)) == nil &&
			args.Runtime != nil && args.Runtime.Model == "acp-pro" && args.Runtime.Effort == "high"
	})
	r.Say("quill say ACP_CFG_OK")
	r.answers("ACP_CFG_OK")
}

func TestACPModelsOnlySetsModelWithoutUnsupportedRuntime(t *testing.T) {
	r := computerWithFlags(t, false, "--models-only")
	r.job.Policy = &protocol.Policy{
		Schema:   2,
		Revision: 2,
		Providers: map[string]map[protocol.Role]protocol.RoleChoice{
			r.job.Kind.ID: {
				protocol.ChatRole: {Model: &protocol.ModelChoice{ID: "acp-pro"}, Effort: "medium"},
			},
		},
	}
	reports := make(chan protocol.Runtime, 4)
	r.job.NewRun = func() (string, int64) { return "run_acp_models", 1 }
	r.job.Report = func(m protocol.Runtime) { reports <- m }
	r.start()
	var args struct {
		Runtime *struct{ Model, Effort string }
	}
	fake.Eventually(t, "CloudReady hears model-only ACP runtime metadata", func() bool {
		args.Runtime = nil
		return json.Unmarshal([]byte(r.ListenArgs()), &args, json.MatchCaseInsensitiveNames(true)) == nil &&
			args.Runtime != nil && args.Runtime.Model == "acp-pro" && args.Runtime.Effort == ""
	})
	r.Say("quill say MODELS_ONLY_OK")
	r.answers("MODELS_ONLY_OK")
	select {
	case m := <-reports:
		t.Fatalf("model-only ACP agent should not emit noisy runtime error, got %+v", m)
	default:
	}
	if !strings.Contains(r.logged(), "does not expose a startup reasoning effort control") {
		t.Fatalf("expected clear fallback log, got %s", r.logged())
	}
}

func TestACPStartupFallsBackGracefullyWhenConfigRejectedOrAbsent(t *testing.T) {
	for _, tc := range []struct {
		name  string
		flags []string
		want  string
	}{
		{"rejected config option", []string{"--config", "--reject-config"}, "could not set startup model"},
		{"no config options advertised", nil, "does not expose a startup model control"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := computerWithFlags(t, false, tc.flags...)
			r.job.Policy = &protocol.Policy{
				Schema:   2,
				Revision: 3,
				Blocks:   []protocol.ModelBlock{{Kind: "family", ID: "acp"}},
				Providers: map[string]map[protocol.Role]protocol.RoleChoice{
					r.job.Kind.ID: {
						protocol.ChatRole: {Model: &protocol.ModelChoice{ID: "acp-pro"}, Effort: "high"},
					},
				},
			}
			reports := make(chan protocol.Runtime, 4)
			r.job.NewRun = func() (string, int64) { return "run_fallback", 1 }
			r.job.Report = func(m protocol.Runtime) { reports <- m }
			r.start()
			r.Say("quill say FALLBACK_OK")
			r.answers("FALLBACK_OK")
			if !strings.Contains(r.logged(), tc.want) {
				t.Fatalf("expected log containing %q, got %s", tc.want, r.logged())
			}
			for len(reports) > 0 {
				m := <-reports
				if m.State == "unsupported" || m.State == "mismatched" {
					t.Fatalf("unexpected error runtime report: %+v", m)
				}
			}
		})
	}
}

func TestACPDiscoverCapturesConfigAndModelsFallback(t *testing.T) {
	for _, tc := range []struct {
		name        string
		flags       []string
		wantModels  int
		wantEfforts int
		wantReason  bool
	}{
		{"configOptions", []string{"--config"}, 2, 3, false},
		{"models fallback", []string{"--models-only"}, 2, 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := computerWithFlags(t, false, tc.flags...)
			inv, err := r.runner.Discover(t.Context(), r.job, r)
			if err != nil {
				t.Fatal(err)
			}
			if err := inv.Check(); err != nil {
				t.Fatal(err)
			}
			if len(inv.Models) != tc.wantModels || len(inv.Models[0].Efforts) != tc.wantEfforts {
				t.Fatalf("unexpected inventory: %+v", inv)
			}
			if inv.ModelReason != "" {
				t.Fatalf("unexpected model reason: %q", inv.ModelReason)
			}
			if (inv.EffortReason != "") != tc.wantReason {
				t.Fatalf("unexpected effort reason: %q", inv.EffortReason)
			}
		})
	}
}

func TestBareSessionOpensAndWithdrawConcurrentSafe(t *testing.T) {
	s := &Session{}
	var wg sync.WaitGroup
	for range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ctx, done := s.opens(context.Background())
			defer done()
			_ = ctx.Err()
			s.withdraw()
		}()
	}
	wg.Wait()
	// Calling opens after stopped must cancel immediately without panicking.
	s.reading.Lock()
	s.stopped = true
	s.reading.Unlock()
	ctx, done := s.opens(context.Background())
	defer done()
	if ctx.Err() == nil {
		t.Fatal("expected canceled context for stopped session")
	}
	// Verify empty Session works cleanly with Verify too.
	r := computerWithFlags(t, false, "--config")
	r.job.Policy = &protocol.Policy{Schema: 2, Revision: 1, Providers: map[string]map[protocol.Role]protocol.RoleChoice{}}
	if err := r.runner.Verify(t.Context(), r.job, r); err != nil {
		t.Fatalf("ACP Verify failed: %v", err)
	}
	_ = agents.Job{}
}
