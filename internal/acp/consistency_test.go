package acp

import (
	"bufio"
	"context"
	"encoding/json/v2"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/fake"
	"github.com/oknormal/cloudready-outpost/internal/keep"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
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

func TestACPStartupDefaultsToMediumEffortWhenAdvertised(t *testing.T) {
	r := computerWithFlags(t, false, "--config")
	reports := make(chan protocol.Runtime, 4)
	r.job.NewRun = func() (string, int64) { return "run_acp_default_med", 1 }
	r.job.Report = func(m protocol.Runtime) { reports <- m }
	r.start()
	select {
	case m := <-reports:
		if m.State != "verified" || m.Model != "acp-default" || m.Effort != "medium" || m.RequestedModel != "" || m.RequestedEffort != "" {
			t.Fatalf("expected unconfigured ACP startup to default to medium effort, got %+v", m)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("missing runtime report", r.logged())
	}
	var args struct {
		Runtime *struct{ Model, Effort string }
	}
	fake.Eventually(t, "CloudReady hears default medium ACP runtime", func() bool {
		args.Runtime = nil
		return json.Unmarshal([]byte(r.ListenArgs()), &args, json.MatchCaseInsensitiveNames(true)) == nil &&
			args.Runtime != nil && args.Runtime.Model == "acp-default" && args.Runtime.Effort == "medium"
	})
	r.Say("quill say DEFAULT_MED_OK")
	r.answers("DEFAULT_MED_OK")
}

func TestACPPreflightRejectsUnacceptedChoiceAndSupportsModelOnly(t *testing.T) {
	t.Run("preflight rejects rejected config option", func(t *testing.T) {
		r := computerWithFlags(t, false, "--config", "--reject-config")
		r.job.Policy = &protocol.Policy{
			Schema:   2,
			Revision: 2,
			Providers: map[string]map[protocol.Role]protocol.RoleChoice{
				r.job.Kind.ID: {
					protocol.ChatRole: {Model: &protocol.ModelChoice{ID: "acp-pro"}, Effort: "high"},
				},
			},
		}
		var reported []protocol.Runtime
		r.job.NewRun = func() (string, int64) { return "run_preflight_reject", 1 }
		r.job.Report = func(m protocol.Runtime) { reported = append(reported, m) }
		if err := r.runner.Verify(t.Context(), r.job, r); err == nil {
			t.Fatal("expected Verify to fail when agent rejects requested setting")
		}
		if len(reported) != 0 {
			t.Fatalf("rejected preflight must not emit verified runtime: %+v", reported)
		}
	})

	t.Run("preflight rejects effort on effort-less agent", func(t *testing.T) {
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
		var reported []protocol.Runtime
		r.job.NewRun = func() (string, int64) { return "run_preflight_no_effort", 1 }
		r.job.Report = func(m protocol.Runtime) { reported = append(reported, m) }
		if err := r.runner.Verify(t.Context(), r.job, r); err == nil {
			t.Fatal("expected Verify to fail when effort is requested on effort-less agent")
		}
		if len(reported) != 0 {
			t.Fatalf("effort-less preflight with effort requested must not emit verified: %+v", reported)
		}
	})

	t.Run("model-only choice verifies on effort-less agent", func(t *testing.T) {
		r := computerWithFlags(t, false, "--models-only")
		r.job.Policy = &protocol.Policy{
			Schema:   2,
			Revision: 3,
			Providers: map[string]map[protocol.Role]protocol.RoleChoice{
				r.job.Kind.ID: {
					protocol.ChatRole: {Model: &protocol.ModelChoice{ID: "acp-pro"}},
				},
			},
		}
		var reported []protocol.Runtime
		r.job.NewRun = func() (string, int64) { return "run_preflight_model_only", 1 }
		r.job.Report = func(m protocol.Runtime) { reported = append(reported, m) }
		if err := r.runner.Verify(t.Context(), r.job, r); err != nil {
			t.Fatalf("expected Verify to succeed for model-only choice on effort-less agent: %v", err)
		}
		if len(reported) != 1 || reported[0].State != "verified" || reported[0].Model != "acp-pro" || reported[0].Effort != "" || reported[0].RequestedModel != "acp-pro" || reported[0].RequestedEffort != "" {
			t.Fatalf("unexpected model-only verified report: %+v", reported)
		}
	})

	t.Run("live fallback does not emit false verified runtime", func(t *testing.T) {
		r := computerWithFlags(t, false, "--config", "--reject-config")
		r.job.Policy = &protocol.Policy{
			Schema:   2,
			Revision: 4,
			Providers: map[string]map[protocol.Role]protocol.RoleChoice{
				r.job.Kind.ID: {
					protocol.ChatRole: {Model: &protocol.ModelChoice{ID: "acp-pro"}, Effort: "high"},
				},
			},
		}
		reports := make(chan protocol.Runtime, 4)
		r.job.NewRun = func() (string, int64) { return "run_live_fallback", 1 }
		r.job.Report = func(m protocol.Runtime) { reports <- m }
		r.start()
		var args struct {
			Runtime *struct{ Model, Effort string }
		}
		fake.Eventually(t, "CloudReady still receives fallback runtime on listen", func() bool {
			args.Runtime = nil
			return json.Unmarshal([]byte(r.ListenArgs()), &args, json.MatchCaseInsensitiveNames(true)) == nil &&
				args.Runtime != nil && args.Runtime.Model == "acp-default" && args.Runtime.Effort == "low"
		})
		r.Say("quill say LIVE_FALLBACK_OK")
		r.answers("LIVE_FALLBACK_OK")
		select {
		case m := <-reports:
			t.Fatalf("live fallback must not emit false verified runtime: %+v", m)
		default:
		}
	})
}

func TestACPPartialConfigOptionUpdateMergesRuntime(t *testing.T) {
	s := &Session{talks: &talks{}}
	s.Opened("sess-merge", true)
	p := protocolOf{s}
	sendUpdate := func(opts []map[string]any) {
		raw, err := json.Marshal(map[string]any{
			"sessionId": "sess-merge",
			"update": map[string]any{
				"sessionUpdate": "config_option_update",
				"configOptions": opts,
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		p.updated(raw)
	}
	sendUpdate([]map[string]any{{"id": "model", "category": "model", "currentValue": "acp-pro"}})
	if got := s.currentRuntime(); got == nil || got.Model != "acp-pro" || got.Effort != "" {
		t.Fatalf("after model update: %+v", got)
	}
	sendUpdate([]map[string]any{{"id": "thought_level", "category": "thought_level", "currentValue": "high"}})
	if got := s.currentRuntime(); got == nil || got.Model != "acp-pro" || got.Effort != "high" {
		t.Fatalf("effort-only update clobbered model: %+v", got)
	}
	sendUpdate([]map[string]any{{"id": "model", "category": "model", "currentValue": "acp-default"}})
	if got := s.currentRuntime(); got == nil || got.Model != "acp-default" || got.Effort != "high" {
		t.Fatalf("model-only update clobbered effort: %+v", got)
	}
}

func TestACPSetModelThenSetEffortPreservesModel(t *testing.T) {
	reqR, reqW := io.Pipe()
	resR, resW := io.Pipe()
	defer reqW.Close()
	defer resW.Close()

	tk := &talk{out: reqW, waiting: map[string]chan Line{}}
	go tk.read(resR, func(Line) {})
	go func() {
		sc := bufio.NewScanner(reqR)
		for sc.Scan() {
			var l Line
			if json.Unmarshal(sc.Bytes(), &l) != nil {
				continue
			}
			var res any
			switch l.Method {
			case "session/set_model":
				res = map[string]any{}
			case "session/set_config_option":
				// Returns only the effort option, omitting any model option.
				res = map[string]any{
					"configOptions": []map[string]any{
						{
							"id":           "thought_level",
							"category":     "thought_level",
							"currentValue": "high",
							"options": []map[string]any{
								{"value": "low", "name": "Low"},
								{"value": "high", "name": "High"},
							},
						},
					},
				}
			}
			raw, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": l.ID, "result": res})
			resW.Write(append(raw, '\n'))
		}
	}()

	var reported []protocol.Runtime
	s := &Session{
		Agent: &keep.Agent{
			Job: agents.Job{
				Start:  "start_1",
				Kind:   settings.Kind{ID: "custom-acp", Name: "Custom ACP"},
				Role:   protocol.ChatRole,
				NewRun: func() (string, int64) { return "run_1", 1 },
				Report: func(m protocol.Runtime) { reported = append(reported, m) },
				Policy: &protocol.Policy{
					Schema:   2,
					Revision: 1,
					Providers: map[string]map[protocol.Role]protocol.RoleChoice{
						"custom-acp": {
							protocol.ChatRole: {Model: &protocol.ModelChoice{ID: "acp-pro"}, Effort: "high"},
						},
					},
				},
			},
		},
		talk:  tk,
		talks: &talks{},
	}
	s.Opened("sess-1", true)

	opts := []discoveryOption{{
		ID:       "thought_level",
		Category: "thought_level",
		Current:  "low",
		Options:  []discoveryItem{{Value: "low", Name: "Low"}, {Value: "high", Name: "High"}},
	}}
	var models sessionModels
	if err := json.Unmarshal([]byte(`{"currentModelId":"acp-default","availableModels":[{"modelId":"acp-default","name":"Default"},{"modelId":"acp-pro","name":"Pro"}]}`), &models); err != nil {
		t.Fatal(err)
	}
	if err := (protocolOf{s}).configureSession(t.Context(), opts, models); err != nil {
		t.Fatalf("configureSession failed: %v", err)
	}
	if got := s.currentRuntime(); got == nil || got.Model != "acp-pro" || got.Effort != "high" {
		t.Fatalf("models.Current clobbered updated model: %+v", got)
	}
	if len(reported) != 1 || reported[0].Model != "acp-pro" || reported[0].Effort != "high" || reported[0].State != "verified" {
		t.Fatalf("unexpected verified report: %+v", reported)
	}
}
