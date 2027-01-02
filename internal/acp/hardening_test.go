package acp

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/chat"
	"github.com/oknormal/cloudready-outpost/internal/fake"
	"github.com/oknormal/cloudready-outpost/internal/fake/hub"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/sandbox"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

// TestSessionConcurrencyStress exercises concurrent opens, withdraw, gate, Question,
// permission, updated, RunsWith/currentRuntime, SetRun/CurrentRun, Opened/Before,
// turn cancellation, and shutdown under -race.
func TestSessionConcurrencyStress(t *testing.T) {
	r := computer(t, false)
	r.says = "yes"
	place, err := r.runner.NewPlace(t.Context(), r.job, r)
	if err != nil {
		t.Fatal(err)
	}
	defer place.End()

	s := r.runner.newSession(place, nil, &talks{})
	s.talk = &talk{out: io.Discard, waiting: map[string]chan Line{}}
	s.Opened("sess-initial", true)
	p := protocolOf{s}

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	var workers sync.WaitGroup
	var callers sync.WaitGroup

	for i := range 12 {
		i := i
		callers.Add(1)
		go func() {
			defer callers.Done()
			for j := range 25 {
				opCtx, done := s.opens(ctx)
				_ = opCtx.Err()
				done()

				_ = s.gate(ctx, sandbox.Command{Argv: []string{"echo", "ok"}, Folder: r.folder})

				u := Command(fmt.Sprintf("tc-%d-%d", i, j), "echo ok", r.folder)
				s.Question(ctx, &workers, u, func(context.Context, bool) {})

				permParams, _ := json.Marshal(map[string]any{
					"sessionId": s.Before(),
					"toolCall":  u,
					"options": []map[string]any{
						{"optionId": "yes", "kind": "allow_once"},
						{"optionId": "no", "kind": "reject_once"},
					},
				})
				p.permission(ctx, Line{ID: jsontext.Value(fmt.Sprintf("%d", i*100+j+1)), Method: "session/request_permission", Params: permParams}, &workers)

				updateTool, _ := json.Marshal(map[string]any{
					"sessionId": s.Before(),
					"update": map[string]any{
						"sessionUpdate": "tool_call",
						"toolCallId":    u.ID,
						"kind":          "execute",
						"title":         "echo ok",
						"status":        "pending",
						"rawInput":      map[string]any{"command": "echo ok"},
					},
				})
				p.updated(updateTool)

				updateChunk, _ := json.Marshal(map[string]any{
					"sessionId": s.Before(),
					"update": map[string]any{
						"sessionUpdate": "agent_message_chunk",
						"content":       map[string]any{"type": "text", "text": "hi"},
					},
				})
				p.updated(updateChunk)

				updateCfg, _ := json.Marshal(map[string]any{
					"sessionId": s.Before(),
					"update": map[string]any{
						"sessionUpdate": "config_option_update",
						"configOptions": []map[string]any{
							{"id": "model", "category": "model", "currentValue": fmt.Sprintf("m-%d", i)},
							{"id": "thought_level", "category": "thought_level", "currentValue": "high"},
						},
					},
				})
				p.updated(updateCfg)

				s.RunsWith(chat.Runtime{Model: fmt.Sprintf("model-%d", j), Effort: "medium"})
				_ = s.currentRuntime()
				s.SetRun(fmt.Sprintf("run-%d-%d", i, j))
				_ = s.CurrentRun()
				_ = s.instructions(false)
				s.Opened(fmt.Sprintf("sess-%d", i), false)
				_ = s.Before()

				if j%5 == 0 {
					s.withdraw()
				}
			}
		}()
	}

	// Simulate turn cancellation + shutdown mid-stress.
	time.Sleep(10 * time.Millisecond)
	s.reading.Lock()
	s.stopped = true
	s.reading.Unlock()
	s.withdraw()
	cancel()

	callers.Wait()
	workers.Wait()
	s.withdraw()

	s.reading.Lock()
	leftOpen := len(s.open)
	s.reading.Unlock()
	if leftOpen != 0 {
		t.Fatalf("expected 0 open questions after withdraw, got %d", leftOpen)
	}

	// Zero-value talk.ask should never panic on nil waiting map.
	var emptyTalk talk
	emptyTalk.out = &bytes.Buffer{}
	askCtx, askCancel := context.WithCancel(context.Background())
	askCancel()
	if err := emptyTalk.ask(askCtx, "ping", map[string]any{}, nil); err == nil {
		t.Fatal("expected canceled error from zero-value talk")
	}
}

// TestSubprocessCrashMidLifecycleCleanup verifies clean failure/recovery,
// process teardown, and temp-dir cleanup when a subprocess crashes mid-turn,
// mid-discovery, mid-tool-call, mid-session/set_config_option, or mid-login.
func TestSubprocessCrashMidLifecycleCleanup(t *testing.T) {
	t.Run("mid-turn crash recovers once then reports Crashed", func(t *testing.T) {
		r := computerWithFlags(t, false, "--forgets")
		r.start()
		// First crash recovers cleanly and replays the interrupted turn.
		once := filepath.Join(r.home, "crash-once")
		r.Say("quill crash " + once + "\nquill say RECOVERED")
		r.answers("RECOVERED")
		// Second crash exhausts recovery and returns protocol.Crashed cleanly.
		r.Say("quill crash")
		var failure *agents.Failure
		if err := r.ends(); !errors.As(err, &failure) || failure.Reason != protocol.Crashed {
			t.Fatalf("expected Crashed failure on second crash, got %v", err)
		}
		r.Gone(t)
	})

	t.Run("mid-discovery crash fails cleanly and cleans up", func(t *testing.T) {
		r := computerWithFlags(t, false, "--crash-on-discover")
		agentsDir := r.runner.Store.Agents()
		before, _ := os.ReadDir(agentsDir)
		if _, err := r.runner.Discover(t.Context(), r.job, r); err == nil {
			t.Fatal("expected discovery error on subprocess crash")
		}
		after, _ := os.ReadDir(agentsDir)
		if len(after) != len(before) {
			t.Fatalf("temp agent dir leaked after discovery crash: before=%d after=%d", len(before), len(after))
		}
	})

	t.Run("mid-tool-call crash recovers cleanly", func(t *testing.T) {
		r := computerWithFlags(t, false, "--forgets", "--crash-on-tool")
		r.start()
		r.Say(`quill tool cloudready reply {"text":"TOOL_RECOVERED"}`)
		r.answers("TOOL_RECOVERED")
		r.stop()
		r.ends()
		r.Gone(t)
	})

	t.Run("mid-set_config_option crash fails Verify and does not hang Run", func(t *testing.T) {
		r := computerWithFlags(t, false, "--config", "--crash-on-config")
		r.job.Policy = &protocol.Policy{
			Schema:   2,
			Revision: 1,
			Providers: map[string]map[protocol.Role]protocol.RoleChoice{
				r.job.Kind.ID: {
					protocol.ChatRole: {Model: &protocol.ModelChoice{ID: "acp-pro"}, Effort: "high"},
				},
			},
		}
		if err := r.runner.Verify(t.Context(), r.job, r); err == nil {
			t.Fatal("expected Verify to fail when subprocess crashes during session/set_config_option")
		}
		r.start()
		var failure *agents.Failure
		if err := r.ends(); !errors.As(err, &failure) || failure.Reason != protocol.Crashed {
			t.Fatalf("expected Crashed failure when set_config_option crashes repeatedly, got %v", err)
		}
		r.Gone(t)
	})

	t.Run("mid-login auth failure returns NotLoggedIn and cleans up", func(t *testing.T) {
		r := computerWithFlags(t, false, "--crash-on-init")
		agentsDir := r.runner.Store.Agents()
		before, _ := os.ReadDir(agentsDir)
		if _, err := r.runner.Discover(t.Context(), r.job, r); err == nil {
			t.Fatal("expected error when subprocess crashes on initialize")
		}
		// Remove login file so session/new returns ACP -32000 auth error.
		r2 := computer(t, false)
		os.Remove(filepath.Join(r2.home, ".quill", "login"))
		var failure *agents.Failure
		if _, err := r2.runner.Discover(t.Context(), r2.job, r2); !errors.As(err, &failure) || failure.Reason != protocol.NotLoggedIn {
			t.Fatalf("expected NotLoggedIn from Discover on -32000 auth error, got %v", err)
		}
		r2.start()
		if err := r2.ends(); !errors.As(err, &failure) || failure.Reason != protocol.NotLoggedIn {
			t.Fatalf("expected NotLoggedIn from Run on -32000 auth error, got %v", err)
		}
		after, _ := os.ReadDir(agentsDir)
		if len(after) != len(before) {
			t.Fatalf("temp agent dir leaked after login failure: before=%d after=%d", len(before), len(after))
		}
	})
}

// TestDiscoveryErrorModes verifies missing binary, -32000 auth error, timeout,
// cancellation, and tool-evidence strictness (tools/list alone vs reply, wrong
// tool, stale message, print-only).
func TestDiscoveryErrorModes(t *testing.T) {
	t.Run("missing binary returns NotInstalled", func(t *testing.T) {
		r := computer(t, false)
		r.job.Kind.Command = []string{filepath.Join(r.home, "does-not-exist-agent"), "acp"}
		var failure *agents.Failure
		if _, err := r.runner.Discover(t.Context(), r.job, r); !errors.As(err, &failure) || failure.Reason != protocol.NotInstalled {
			t.Fatalf("expected NotInstalled, got %v", err)
		}
	})

	t.Run("discovery timeout cancels cleanly", func(t *testing.T) {
		r := computerWithFlags(t, false, "--hang-on-discover")
		ctx, cancel := context.WithTimeout(t.Context(), 150*time.Millisecond)
		defer cancel()
		_, err := r.runner.Discover(ctx, r.job, r)
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("expected DeadlineExceeded on discovery timeout, got %v", err)
		}
	})

	t.Run("discovery cancellation stops subprocess cleanly", func(t *testing.T) {
		r := computerWithFlags(t, false, "--hang-on-discover")
		ctx, cancel := context.WithCancel(t.Context())
		go func() {
			time.Sleep(100 * time.Millisecond)
			cancel()
		}()
		_, err := r.runner.Discover(ctx, r.job, r)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected Canceled on discovery cancel, got %v", err)
		}
	})

	t.Run("tool discovery strictness matrix", func(t *testing.T) {
		cases := []struct {
			name      string
			flags     []string
			wantTools protocol.Could
		}{
			{"matching reply tool call passes", nil, protocol.Does},
			{"tools/list alone does not pass", []string{"--list-only"}, protocol.Untried},
			{"wrong tool does not pass", []string{"--wrong-tool"}, protocol.Doesnt},
			{"stale reply text does not pass", []string{"--stale"}, protocol.Doesnt},
			{"print only without MCP does not pass", []string{"--print-only"}, protocol.Doesnt},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				r := computerWithFlags(t, false, tc.flags...)
				found, err := r.runner.Test(t.Context(), r.job, func(string) {})
				if err != nil {
					t.Fatalf("Test failed unexpectedly: %v", err)
				}
				if found.Can.Tools != tc.wantTools {
					t.Fatalf("Can.Tools = %q, want %q", found.Can.Tools, tc.wantTools)
				}
			})
		}
	})
}

// TestACPQueueingFallbackNoDuplicatesNoLostFollowup verifies that for an ACP
// agent without native steering, a follow-up arriving mid-turn never cancels
// the active turn, is never duplicated, and is never lost.
func TestACPQueueingFallbackNoDuplicatesNoLostFollowup(t *testing.T) {
	t.Run("queued to next turn without interrupting active turn", func(t *testing.T) {
		r := computer(t, false)
		r.start()
		// Active turn sleeps briefly then finishes normally without calling a CloudReady tool.
		r.Say("quill run sleep 0.3\nquill say TURN_ONE_DONE")
		fake.Eventually(t, "turn one working", r.busy)
		// Deliver follow-up via Notified while turn 1 is active.
		r.Say("quill say FOLLOWUP_UNIQUE")
		r.sent <- struct{}{}
		r.answers("TURN_ONE_DONE")
		r.answers("FOLLOWUP_UNIQUE")
		// Verify no duplicate delivery.
		time.Sleep(150 * time.Millisecond)
		count := 0
		for _, line := range r.Said() {
			if strings.Contains(line, "FOLLOWUP_UNIQUE") {
				count++
			}
		}
		if count != 1 {
			t.Fatalf("expected FOLLOWUP_UNIQUE exactly once, got %d in %v", count, r.Said())
		}
	})

	t.Run("reconnect recovery continues session cleanly", func(t *testing.T) {
		r := computerWithFlags(t, false, "--config")
		r.start()
		r.Say("quill say BEFORE_RECONNECT")
		r.answers("BEFORE_RECONNECT")
		// Simulate server reconnect signal + another turn.
		r.mu.Lock()
		oldBack := r.back
		r.back = make(chan struct{})
		r.mu.Unlock()
		close(oldBack)
		r.Say("quill say AFTER_RECONNECT")
		r.answers("AFTER_RECONNECT")
		if sessions := r.Sessions(); len(sessions) == 0 {
			t.Fatal("expected active session")
		}
	})
}

// Keep unused settings import referenced if needed by tests above.
var _ = settings.WayACP

type lateAskHost struct {
	*try
	asked   chan struct{}
	release chan struct{}
	lateYes bool
	sawDone bool
	mu      sync.Mutex
}

func (h *lateAskHost) Ask(ctx context.Context, _ protocol.Asked, _, _ string, _ ...protocol.Why) (agents.Answer, error) {
	close(h.asked)
	if h.lateYes {
		<-h.release
		return agents.Answer{Allow: true}, nil
	}
	select {
	case <-ctx.Done():
		h.mu.Lock()
		h.sawDone = true
		h.mu.Unlock()
		return agents.Answer{}, ctx.Err()
	case <-h.release:
		return agents.Answer{Allow: true}, nil
	}
}

func TestServeWithdrawsPendingTool(t *testing.T) {
	for _, tc := range []struct {
		name    string
		lateYes bool
	}{
		{"withdraw cancels pending ask", false},
		{"late yes after withdraw is refused", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := computer(t, false)
			r.job.Settings.Permissions.PushMain = protocol.Ask
			h := hub.New(t)
			os.Remove(filepath.Join(r.folder, "README.md"))
			h.Project(r.folder)
			host := &lateAskHost{try: r, asked: make(chan struct{}), release: make(chan struct{}), lateYes: tc.lateYes}
			place, err := r.runner.NewPlace(t.Context(), r.job, host)
			if err != nil {
				t.Fatal(err)
			}
			defer place.End()
			s := r.runner.newSession(place, nil, &talks{})
			req := jsontext.Value(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"push","arguments":{"branch":"main"}}}`)
			done := make(chan any, 1)
			go func() {
				done <- s.serve(t.Context(), req)
			}()
			select {
			case <-host.asked:
			case <-time.After(5 * time.Second):
				t.Fatal("permission was not asked")
			}
			s.withdraw()
			if tc.lateYes {
				close(host.release)
			}
			var got any
			select {
			case got = <-done:
			case <-time.After(5 * time.Second):
				close(host.release)
				t.Fatal("serve did not end after withdraw")
			}
			if !tc.lateYes {
				host.mu.Lock()
				sawDone := host.sawDone
				host.mu.Unlock()
				if !sawDone {
					t.Error("expected pending Ask context to be canceled by withdraw")
				}
			}
			if h.Has() != "main:first" {
				t.Errorf("remote changed after withdraw: %s", h.Has())
			}
			raw, _ := json.Marshal(got)
			if !strings.Contains(string(raw), `"isError":true`) {
				t.Errorf("expected tool error after withdraw, got %s", raw)
			}
		})
	}
}
