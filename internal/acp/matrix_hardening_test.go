package acp_test

import (
	"encoding/json/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/acp"
	"github.com/oknormal/cloudready-outpost/internal/fake"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

// TestMultiAgentACPConsistencyMatrix verifies consistent chat startup model/effort
// handling (including legacy blocks/planning/execution never blocking startup),
// steering/queueing fallback, and clean restart recovery across Antigravity,
// Gemini, Codex, and custom ACP agents.
func TestMultiAgentACPConsistencyMatrix(t *testing.T) {
	acpAgents := []struct {
		name    string
		id      string
		binName string
		args    []string
		login   string
	}{
		{name: "antigravity", id: "antigravity", binName: "agy", args: []string{"acp", "--config"}, login: ".quill/login"},
		{name: "gemini", id: "gemini", binName: "gemini", args: []string{"--acp", "--config"}, login: ".quill/login"},
		{name: "custom-acp", id: "custom-acp", binName: "custom-agent", args: []string{"acp", "--config"}, login: ".quill/login"},
	}

	for _, tc := range acpAgents {
		t.Run(tc.name, func(t *testing.T) {
			r := acp.Computer(t, false)
			program, err := os.ReadFile(r.Job().Kind.Command[0])
			if err != nil {
				t.Fatal(err)
			}
			ext := filepath.Ext(r.Job().Kind.Command[0])
			binPath := filepath.Join(r.Home(), "apps", tc.binName+ext)
			r.Write("apps/"+tc.binName+ext, string(program))
			if err := os.Chmod(binPath, 0o700); err != nil {
				t.Fatal(err)
			}
			r.Write(tc.login, "ok")
			r.Job().Kind = settings.Kind{
				ID:      tc.id,
				Name:    tc.name,
				Way:     settings.WayACP,
				Command: append([]string{binPath}, tc.args...),
				Login:   []string{},
				On:      true,
			}
			// Legacy policy with blocks + planning + execution must NEVER block chat startup.
			r.Job().Policy = &protocol.Policy{
				Schema:   2,
				Revision: 7,
				Blocks: []protocol.ModelBlock{
					{Kind: "exact", ID: "acp-pro"},
					{Kind: "family", ID: "acp"},
				},
				Roles: protocol.RoleChoices{
					Planning:  protocol.RoleChoice{Model: &protocol.ModelChoice{ID: "blocked-plan"}, Effort: "low"},
					Execution: protocol.RoleChoice{Model: &protocol.ModelChoice{ID: "blocked-exec"}, Effort: "low"},
				},
				Providers: map[string]map[protocol.Role]protocol.RoleChoice{
					tc.id: {
						protocol.ChatRole:      {Model: &protocol.ModelChoice{ID: "acp-pro"}, Effort: "high"},
						protocol.PlanningRole:  {Model: &protocol.ModelChoice{ID: "nonexistent"}, Effort: "low"},
						protocol.ExecutionRole: {Model: &protocol.ModelChoice{ID: "nonexistent"}, Effort: "low"},
					},
				},
			}
			reports := make(chan protocol.Runtime, 4)
			r.Job().NewRun = func() (string, int64) { return "run_" + tc.id, 1 }
			r.Job().Report = func(m protocol.Runtime) { reports <- m }

			r.Start()
			select {
			case m := <-reports:
				if m.State != "verified" || m.Model != "acp-pro" || m.Effort != "high" {
					t.Fatalf("%s: unexpected runtime report %+v", tc.name, m)
				}
			case <-time.After(5 * time.Second):
				t.Fatalf("%s: missing verified runtime report; log:\n%s", tc.name, r.Logged())
			}

			// Verify CloudReady receives runtime metadata on Listen.
			var args struct {
				Runtime *struct{ Model, Effort string }
			}
			fake.Eventually(t, tc.name+" reports runtime on listen", func() bool {
				args.Runtime = nil
				return json.Unmarshal([]byte(r.ListenArgs()), &args, json.MatchCaseInsensitiveNames(true)) == nil &&
					args.Runtime != nil && args.Runtime.Model == "acp-pro" && args.Runtime.Effort == "high"
			})

			// Verify basic turn and deterministic crash restart recovery.
			r.Say("quill say MATRIX_OK_" + tc.id)
			r.Answers("MATRIX_OK_" + tc.id)

			crashOnce := filepath.Join(r.Home(), "crash-once-"+tc.id)
			r.Say("quill crash " + crashOnce)
			fake.Eventually(t, tc.name+" restarted after crash", func() bool {
				return len(r.Sessions()) >= 2
			})
			r.Say("quill say AFTER_CRASH_" + tc.id)
			r.Answers("AFTER_CRASH_" + tc.id)

			// Verify restart recovery after Outpost-initiated restart.
			r.Again()
			r.Say("quill say AFTER_AGAIN_" + tc.id)
			r.Answers("AFTER_AGAIN_" + tc.id)
		})
	}

	t.Run("codex steering no duplicate delivery and legacy policy non-blocking", func(t *testing.T) {
		r := codexHere(t, false, "--policy")
		p := personalPolicy("test-model", "low")
		p.Schema = 2
		p.Blocks = []protocol.ModelBlock{{Kind: "exact", ID: "test-model"}, {Kind: "family", ID: "test"}}
		p.Providers["codex"] = map[protocol.Role]protocol.RoleChoice{
			protocol.ChatRole:      {Model: &protocol.ModelChoice{ID: "test-model"}, Effort: "low"},
			protocol.PlanningRole:  {Model: &protocol.ModelChoice{ID: "missing"}, Effort: "high"},
			protocol.ExecutionRole: {Model: &protocol.ModelChoice{ID: "missing"}, Effort: "high"},
		}
		r.Job().Policy = p
		r.Job().Role = protocol.ChatRole
		r.Start()

		r.Say("quill until\nquill say CODEX_FIRST")
		fake.Eventually(t, "codex working", r.Busy)
		time.Sleep(150 * time.Millisecond)
		r.Tells("quill say CODEX_STEER_ONCE")
		said := r.Answers("CODEX_STEER_ONCE")
		if !strings.Contains(said, "CODEX_FIRST") {
			t.Fatalf("expected steered follow-up in same turn, got %q", said)
		}
		// Ensure steered follow-up is not replayed as a duplicate turn.
		r.Say("quill say CODEX_NEXT")
		r.Answers("CODEX_NEXT")
		steerCount := 0
		for _, line := range r.Said() {
			if strings.Contains(line, "CODEX_STEER_ONCE") {
				steerCount++
			}
		}
		if steerCount != 1 {
			t.Fatalf("expected CODEX_STEER_ONCE once, got %d in %v", steerCount, r.Said())
		}
		if sessions := r.Sessions(); len(sessions) == 0 || slices.Contains(sessions, "") {
			t.Fatalf("unexpected codex sessions: %v", sessions)
		}
	})
}
