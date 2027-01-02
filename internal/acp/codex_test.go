package acp_test

import (
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/acp"
	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/codex"
	"github.com/oknormal/cloudready-outpost/internal/fake"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

// codexHere is a computer with Codex, for which Quill stands in. See its codex.go.
func codexHere(t *testing.T, boxed bool, flags ...string) *acp.Try {
	r := acp.Computer(t, boxed)
	program, err := os.ReadFile(r.Job().Kind.Command[0])
	if err != nil {
		t.Fatal(err)
	}
	name := "codex" + filepath.Ext(r.Job().Kind.Command[0])
	at := filepath.Join(r.Home(), "apps", "codex-1", name)
	r.Write("apps/codex-1/"+name, string(program))
	os.Chmod(at, 0o700)
	r.Write(".codex/auth.json", "SECRET-OF-CODEX")
	r.Write(".codex/config.toml", "of the person")
	r.Write(".codex/ipc/socket", "")
	r.Codex(settings.Kind{ID: "codex", Name: "Codex", Way: settings.WayCodex, Command: append([]string{at, "app-server"}, flags...), Login: []string{}, On: true}, codex.Home(), codex.Speaks)
	r.Asks()
	p := r.May0()
	p.Edit, p.Commands = protocol.Ask, protocol.Ask
	return r
}

func TestCodex(t *testing.T) {
	acp.Both(t, func(t *testing.T, boxed bool) {
		r := codexHere(t, boxed)
		r.Start()
		does := func(n int, text string) (said, asked string) {
			t.Helper()
			r.Say(fmt.Sprintf("%s\nquill say END%d", text, n))
			return r.Answers(fmt.Sprintf("END%d", n)), r.Questions()
		}
		for i, one := range []struct{ does, said, asked string }{
			{"quill run echo hi > made; cat made", "[hi]", "commands: echo hi > made; cat made in dev/shop"},
			{"quill edit new.txt it", "[wrote]", "edit: ~/dev/shop/new.txt in dev/shop"},
			{"quill helper echo $((40+2))", "[42]", "commands: echo $((40+2)) in dev/shop"},
			{"quill more", `{\"decision\":\"decline\"}{\"decision\":\"decline\"}`, ""},
			{"quill root", `{\"decision\":\"decline\"}`, ""},
			{"quill permits", `\"permissions\":{}`, ""},
			{"quill run git push origin main", "NOT ALLOWED", ""},
			{"quill tool outpost push {}", "say which repository", ""},
			{"quill async First\nquill say Then", `First\n\nThen`, ""},
		} {
			if said, asked := does(i, one.does); !strings.Contains(said, one.said) || asked != one.asked {
				t.Errorf("%s: %s, asked %q", one.does, said, asked)
			}
		}
		r.Says("no")
		if said, _ := does(20, "quill run touch no\nquill edit no x"); strings.Count(said, "NOT ALLOWED") != 2 {
			t.Error(said)
		}
		if _, err := os.Stat(r.Folder() + "/no"); err == nil {
			t.Error("it did what was refused")
		}
		// What it was started with
		var with struct {
			Policy       string `json:"approvalPolicy"`
			Reviewer     string `json:"approvalsReviewer"`
			Instructions string `json:"developerInstructions"`
			Config       struct {
				Features map[string]bool
				Servers  map[string]struct{ Enabled *bool } `json:"mcp_servers"`
				Projects map[string]struct {
					Trust string `json:"trust_level"`
				}
				Notify []string
				Shell  struct{ Set map[string]string } `json:"shell_environment_policy"`
			}
		}
		data, _ := os.ReadFile(r.Home() + "/.codex/thread-start.json")
		if err := json.Unmarshal(data, &with, json.MatchCaseInsensitiveNames(true)); err != nil {
			t.Fatal(err)
		}
		c := with.Config
		if with.Policy != "untrusted" || with.Reviewer != "user" || !strings.Contains(with.Instructions, "TANGERINE") ||
			!strings.Contains(with.Instructions, "never ask for permission yourself") || strings.Contains(with.Instructions, "have it ask") || c.Notify == nil || len(c.Notify) > 0 {
			t.Error(string(data))
		}
		for _, name := range []string{"unified_exec_tty", "apps", "hooks", "tried_out"} {
			if on, said := c.Features[name]; on || !said {
				t.Error(name, "is on")
			}
		}
		if _, said := c.Features["shell"]; said {
			t.Error("it changed what is as usual")
		}
		for name, ours := range map[string]bool{"mine": false, "cloudready": false, "cloudready-chat": true, "outpost": true} {
			if s, there := c.Servers[name]; !there || (s.Enabled == nil) != ours {
				t.Error(name, string(data))
			}
		}
		for _, folder := range []string{r.Folder(), r.Home(), filepath.VolumeName(r.Home()) + string(filepath.Separator)} {
			if c.Projects[folder].Trust != "untrusted" {
				t.Error("it trusts", folder)
			}
		}
		if mine, _ := os.ReadFile(r.Home() + "/.codex/config.toml"); string(mine) != "of the person" {
			t.Error("its settings changed")
		}
		if (c.Shell.Set["GIT_CONFIG_KEY_0"] == "core.hooksPath") == boxed { // the sandbox has it by itself
			t.Error("hooks of Git:", c.Shell)
		}
		if boxed {
			// Its login is for itself, and what leads out of the sandbox isn't there
			r.Says("yes")
			if said, _ := does(21, "quill run ls -A ~/.codex"); !acp.Closed(said) {
				t.Error(said)
			}
			if said, _ := does(22, "quill open "+r.Home()+"/.codex/auth.json"); !strings.Contains(said, "SECRET-OF-CODEX") {
				t.Error(said)
			}
			if said, _ := does(23, "quill open "+r.Home()+"/.codex/ipc/socket"); !acp.Closed(said) {
				t.Error(said)
			}
		}
	})
}

func TestCodexReportsSessionModelAndEffort(t *testing.T) {
	r := codexHere(t, false, "--runtime")
	check := func(model, effort string) {
		t.Helper()
		var args struct {
			Runtime *struct{ Model, Effort string }
		}
		fake.Eventually(t, "CloudReady has the Codex session metadata", func() bool {
			args.Runtime = nil
			return json.Unmarshal([]byte(r.ListenArgs()), &args, json.MatchCaseInsensitiveNames(true)) == nil &&
				args.Runtime != nil && args.Runtime.Model == model && args.Runtime.Effort == effort
		})
	}
	r.Start()
	check("gpt-6", "medium")
	r.Again()
	check("gpt-6", "")
}

func TestCodexGetsMessagesWhileItWorks(t *testing.T) {
	acp.Both(t, func(t *testing.T, boxed bool) {
		r := codexHere(t, boxed)
		r.Start()
		r.Say("quill until\nquill say FIRST")
		fake.Eventually(t, "it works", r.Busy)
		time.Sleep(300 * time.Millisecond)
		r.Tells("quill say SECOND")
		if said := r.Answers("SECOND"); !strings.Contains(said, "FIRST") {
			t.Error("this came as another turn:", said)
		}
		r.Say("quill wait")
		fake.Eventually(t, "it works again", r.Busy)
		time.Sleep(300 * time.Millisecond)
		r.Stops()
		r.Say("quill say BACK")
		r.Answers("BACK")
		r.Again()
		r.Say("quill turns")
		r.Answers("5 turns") // with the one that says that it was started again
		if is := r.Sessions(); len(is) != 2 || is[0] != is[1] {
			t.Error(is)
		}
	})
}

func TestCodexProposesSettings(t *testing.T) {
	acp.Both(t, func(t *testing.T, boxed bool) {
		r := codexHere(t, boxed)
		s := r.Settled()
		r.Start()
		s.Proposes()
	})
}

func TestCodexReportsNativeTurns(t *testing.T) {
	r := codexHere(t, false)
	r.EnableTurns()
	r.Start()
	wait := func(state, delivery string) {
		t.Helper()
		fake.Eventually(t, "Codex reports "+state, func() bool {
			return slices.ContainsFunc(r.Said(), func(s string) bool {
				return strings.HasPrefix(s, "report_turn ") && strings.Contains(s, `"state":"`+state+`"`) &&
					(delivery == "" || strings.Contains(s, `"delivery":"`+delivery+`"`))
			})
		})
	}
	r.Say("quill until\nquill say FIRST")
	wait("started", "delivery-1")
	if got := r.Said(); len(got) != 1 {
		t.Fatalf("expected the native start before any agent tool, got %v", got)
	}
	r.Tells("quill say STEERED")
	r.Answers("STEERED")
	wait("steered", "delivery-2")
	wait("completed", "")
	r.Say("quill wait")
	wait("started", "delivery-3")
	r.Stops()
	wait("interrupted", "")
}

func TestCodexReportsCumulativeScheduledUsage(t *testing.T) {
	r := codexHere(t, false)
	r.EnableUsage()
	r.LoseFinalUsageAcknowledgement()
	r.Start()
	r.Say("quill usage 1120 46 900\nquill usage 1850 334 1200\nquill usage 1120 46 900\nquill usage 1850 334 1200\nquill say DONE")
	r.Answers("DONE")
	final := func() []string {
		lines := r.Said()
		return slices.DeleteFunc(lines, func(line string) bool {
			return !strings.HasPrefix(line, "report_usage ") || !strings.Contains(line, `"final":true`)
		})
	}
	fake.Eventually(t, "the same final count is retried after losing its acknowledgement", func() bool { return len(final()) >= 2 })
	reports := final()
	if reports[0] != reports[1] ||
		!strings.Contains(reports[0], `"delivery":"delivery-1"`) ||
		!strings.Contains(reports[0], `"complete":true,"tokens":{"input":1850,"output":334,"cached":1200}`) {
		t.Fatal(reports)
	}
	r.Say("quill usage 2000 400 1250\nquill say AGAIN")
	r.Answers("AGAIN")
	fake.Eventually(t, "history from an earlier prompt makes the total unavailable", func() bool {
		return slices.ContainsFunc(final(), func(line string) bool {
			return strings.Contains(line, `"delivery":"delivery-2"`) && strings.Contains(line, `"complete":false`)
		})
	})
}

func TestCodexBeginsOnceCloudReadyIsThere(t *testing.T) {
	r := codexHere(t, false)
	r.EnableTurns()
	r.Down(true)
	time.AfterFunc(2*time.Second, func() { r.Down(false) })
	r.Start()
	r.Say("quill say HELLO")
	r.Answers("HELLO")
}

// A message that isn't taken would come again at once.
func TestCodexRefusesATurn(t *testing.T) {
	for why, needs := range map[string]string{"The input is too long": "+turn-failed The input is too long", "429 Too many requests": "+usage-limit 429 Too many requests"} {
		r := codexHere(t, false)
		r.EnableTurns()
		r.Start()
		r.Say("quill refuse " + why)
		fake.Eventually(t, "the person hears that", func() bool { return r.Needed() == needs })
		states := func() (all []string) {
			for _, line := range r.Said() {
				if _, of, ok := strings.Cut(line, `"state":"`); ok && strings.HasPrefix(line, "report_turn ") {
					state, _, _ := strings.Cut(of, `"`)
					all = append(all, state)
				}
			}
			return all
		}
		fake.Eventually(t, "the turn is over", func() bool { return len(states()) > 0 && !slices.Equal(states(), []string{"started"}) })
		if got := states(); !slices.Equal(got, []string{"started", "failed"}) {
			t.Error(why, got)
		}
	}
}

func TestCodexSaysWhenItsLimitEnds(t *testing.T) {
	r := codexHere(t, false)
	defer func() {
		if t.Failed() {
			t.Logf("in the chat:\n%s\nlog:\n%s", strings.Join(r.Said(), "\n"), r.Logged())
		}
	}()
	r.Start()
	fake.Eventually(t, "Codex is listening", func() bool { return r.Listens() > 0 })
	file, ends := r.Home()+"/limit", time.Now().Add(3*time.Second).Truncate(time.Second)
	r.Write("limit", fmt.Sprint(ends.Unix()))
	r.Say("quill limit " + file + "\nquill say AFTER")
	fake.Eventually(t, "it needs that", func() bool { return r.Needed() != "" })
	if !r.Until().Equal(ends) || r.Needed() != "+usage-limit You are at your limit" {
		t.Error(r.Until(), ends, r.Needed())
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	// Outpost waits another five seconds after the reset before it retries.
	// Leave time for the retry to get through both processes on a busy runner.
	fake.EventuallyWithin(t, time.Until(ends)+20*time.Second, "it answers after the limit", func() bool {
		return slices.ContainsFunc(r.Said(), func(reply string) bool { return strings.Contains(reply, "AFTER") })
	})
	if early := time.Until(ends); early > 0 {
		t.Error("it tried too early", early)
	}
	r.Say("quill fail")
	fake.Eventually(t, "it says that", func() bool { return strings.Contains(r.Needed(), "+turn-failed The stream ended") })
	r.Say("quill logout")
	var failure *agents.Failure
	if err := r.Ends(); !errors.As(err, &failure) || failure.Reason != protocol.NotLoggedIn {
		t.Error(err)
	}
}

func TestTheTestOfCodex(t *testing.T) {
	acp.Both(t, func(t *testing.T, boxed bool) {
		for flag, want := range map[string]protocol.Could{"--plan": protocol.Does, "--key": protocol.Doesnt} {
			r := codexHere(t, boxed, flag)
			found, err := r.Test(func(string) {})
			if err != nil || found.Version != "0.180.0" || found.Can != (protocol.Can{Tools: protocol.Does, Asks: protocol.Does, Resume: protocol.Does, Steer: protocol.Does, Limit: want}) {
				t.Errorf("%s: %+v %v", flag, found, err)
			}
		}
	})
}

func TestNativeAccessUsesCompletedToolReports(t *testing.T) {
	acp.Both(t, func(t *testing.T, boxed bool) {
		r := codexHere(t, boxed)
		r.Job().Settings.Permissions.Commands = protocol.Allow
		r.Job().Settings.Permissions.Edit = protocol.Allow
		checks := map[string]agents.TestCheck{}
		r.Job().TestCheck = func(c agents.TestCheck) { checks[c.ID] = c }
		found, err := r.Test(func(string) {})
		if err != nil {
			t.Fatal(err)
		}
		if found.Can.Asks != protocol.Does || found.Can.Steer != protocol.Does {
			t.Fatal(found.Can)
		}
		for _, command := range []string{"pwd", "git status"} {
			if !strings.Contains(checks["command"].Detail, command+": passed (shell tool completed)") {
				t.Fatal(checks["command"])
			}
		}
		if checks["edit"].State != "passed" {
			t.Fatal(checks["edit"])
		}
	})
}

func TestWhyCodexDoesNotStart(t *testing.T) {
	for flag, want := range map[string]struct {
		why  protocol.Reason
		says string
	}{
		"--version=0.99.1": {protocol.Outdated, "codex update"},
		"--never":          {protocol.Other, "Update Outpost"},
		"--typed":          {protocol.Other, "can't be turned off"},
		"--other":          {protocol.Other, "codex-acp"},
		"":                 {protocol.NotLoggedIn, "codex login"},
	} {
		r := codexHere(t, false, flag)
		if flag == "" {
			os.Remove(filepath.Join(r.Home(), ".codex/auth.json"))
		}
		r.Start()
		var failure *agents.Failure
		if err := r.Ends(); !errors.As(err, &failure) || failure.Reason != want.why || !strings.Contains(err.Error(), want.says) {
			t.Errorf("%s: %v", flag, err)
		}
	}
}

func personalPolicy(model, effort string) *protocol.Policy {
	c := protocol.RoleChoice{Model: &protocol.ModelChoice{ID: model}, Effort: effort}
	return &protocol.Policy{Revision: 1, Roles: protocol.RoleChoices{Chat: c, Planning: c, Execution: c}, Providers: map[string]map[protocol.Role]protocol.RoleChoice{}, Blocks: []protocol.ModelBlock{}}
}

func TestCodexChatStartupAppliesModelAndEffortAndFallsBackGracefully(t *testing.T) {
	t.Run("applies chat startup choice", func(t *testing.T) {
		r := codexHere(t, false, "--policy")
		r.Job().Policy = personalPolicy("test-model", "low")
		r.Job().Role = protocol.ChatRole
		reports := make(chan protocol.Runtime, 8)
		r.Job().NewRun = func() (string, int64) { return "run_test", 1 }
		r.Job().Report = func(m protocol.Runtime) { reports <- m }
		r.Start()
		select {
		case report := <-reports:
			if report.State != "verified" || report.Model != "test-model" || report.Effort != "low" || report.RequestedModel != "test-model" || report.RequestedEffort != "low" {
				t.Fatalf("unexpected report: %+v", report)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("no runtime report", r.Logged())
		}
		r.Say("quill say POLICY_OK")
		r.Answers("POLICY_OK")
	})

	t.Run("ignores legacy blocks and unavailable choices without breaking startup", func(t *testing.T) {
		for _, tc := range []struct {
			name, model, effort string
			expectVerified      bool
		}{
			{"legacy block", "test-model", "low", true},
			{"unavailable model falls back", "unavailable-model", "low", false},
			{"unavailable effort falls back", "test-model", "high", false},
		} {
			t.Run(tc.name, func(t *testing.T) {
				r := codexHere(t, false, "--policy")
				p := personalPolicy(tc.model, tc.effort)
				p.Blocks = []protocol.ModelBlock{{Kind: "family", ID: "test"}}
				r.Job().Policy = p
				r.Job().Role = protocol.ChatRole
				reports := make(chan protocol.Runtime, 4)
				r.Job().NewRun = func() (string, int64) { return "run_fallback", 1 }
				r.Job().Report = func(m protocol.Runtime) { reports <- m }
				r.Start()
				r.Say("quill say FALLBACK_OK")
				r.Answers("FALLBACK_OK")
				state := "unsupported"
				if tc.expectVerified {
					state = "verified"
				}
				select {
				case m := <-reports:
					if m.State != state || m.Model != "test-model" || m.Effort == "" || m.RequestedModel != tc.model || m.RequestedEffort != tc.effort || (m.Detail == "") != tc.expectVerified {
						t.Errorf("the chat hears %+v", m)
					}
				default:
					t.Error("the chat hears nothing of the model")
				}
			})
		}
	})
}

func TestCodexChatStartupDefaultsToMediumEffort(t *testing.T) {
	t.Run("unconfigured chat startup prefers medium when supported", func(t *testing.T) {
		r := codexHere(t, false, "--policy")
		r.Start()
		r.Say("quill say DEFAULT_MED_OK")
		r.Answers("DEFAULT_MED_OK")
		data, err := os.ReadFile(r.Home() + "/.codex/thread-start.json")
		if err != nil {
			t.Fatal(err)
		}
		var thread struct {
			Config struct {
				Effort string `json:"model_reasoning_effort"`
			} `json:"config"`
		}
		if err := json.Unmarshal(data, &thread); err != nil {
			t.Fatal(err)
		}
		if thread.Config.Effort != "medium" {
			t.Fatalf("expected thread-start model_reasoning_effort=medium, got %q (%s)", thread.Config.Effort, string(data))
		}
		turnData, err := os.ReadFile(r.Home() + "/.codex/turn-start.json")
		if err != nil {
			t.Fatal(err)
		}
		var turn map[string]any
		if err := json.Unmarshal(turnData, &turn); err != nil {
			t.Fatal(err)
		}
		if _, has := turn["effort"]; has {
			t.Fatalf("default effort should not inject explicit turn override: %v", turn)
		}
	})

	t.Run("model without medium support falls back gracefully", func(t *testing.T) {
		r := codexHere(t, false, "--policy", "--versioned-models")
		r.Start()
		r.Say("quill say NO_MED_OK")
		r.Answers("NO_MED_OK")
		data, err := os.ReadFile(r.Home() + "/.codex/thread-start.json")
		if err != nil {
			t.Fatal(err)
		}
		var thread struct {
			Config struct {
				Effort string `json:"model_reasoning_effort"`
			} `json:"config"`
		}
		if err := json.Unmarshal(data, &thread); err != nil {
			t.Fatal(err)
		}
		if thread.Config.Effort != "" {
			t.Fatalf("expected empty model_reasoning_effort when medium is unsupported, got %q", thread.Config.Effort)
		}
	})

	t.Run("preflight rejects model mismatch", func(t *testing.T) {
		r := codexHere(t, false, "--policy", "--mismatch")
		r.Job().Policy = personalPolicy("test-model", "low")
		r.Job().Role = protocol.ChatRole
		r.Job().NewRun = func() (string, int64) { return "run_mismatch", 1 }
		if err := r.Verify(); err == nil {
			t.Fatal("expected Verify to fail when Codex returns a different model")
		}
	})
}

func TestCodexProductChatEffortOnlyAndNonChatRolesDoNotEnforce(t *testing.T) {
	for _, tc := range []struct {
		name          string
		role, managed protocol.Role
		effort        string
		expectSend    bool
	}{
		{"chat effort only", protocol.ChatRole, protocol.ChatRole, "low", true},
		{"planning choice ignored at launch", protocol.PlanningRole, protocol.PlanningRole, "medium", false},
		{"execution choice ignored at launch", protocol.ExecutionRole, protocol.ExecutionRole, "medium", false},
		{"ancestor keeps provider defaults", protocol.ChatRole, protocol.ExecutionRole, "medium", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := codexHere(t, false, "--policy")
			p := personalPolicy("test-model", "medium")
			p.Schema = 2
			p.Providers = map[string]map[protocol.Role]protocol.RoleChoice{"codex": {tc.managed: {Effort: "low"}}}
			r.Job().Policy, r.Job().Role = p, tc.role
			r.Job().NewRun = func() (string, int64) { return "run_product", 1 }
			reports := make(chan protocol.Runtime, 8)
			r.Job().Report = func(m protocol.Runtime) { reports <- m }
			r.Start()
			select {
			case m := <-reports:
				requested := ""
				if tc.expectSend {
					requested = "low"
				}
				if m.State != "verified" || m.Model != "test-model" || m.Effort != tc.effort || m.RequestedModel != "" || m.RequestedEffort != requested {
					t.Fatalf("wrong product runtime: %+v", m)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("no product runtime", r.Logged())
			}
			r.Say("quill say PRODUCT_OK")
			r.Answers("PRODUCT_OK")
			data, err := os.ReadFile(r.Home() + "/.codex/turn-start.json")
			if err != nil {
				t.Fatal(err)
			}
			var turn map[string]any
			if json.Unmarshal(data, &turn) != nil {
				t.Fatal("invalid turn")
			}
			if _, has := turn["model"]; has {
				t.Fatal("inherited model was sent as an explicit override", turn)
			}
			if tc.expectSend && turn["effort"] != "low" {
				t.Fatal("effort-only choice was lost", turn)
			}
			if !tc.expectSend {
				if _, has := turn["effort"]; has {
					t.Fatal("inherited effort was overridden", turn)
				}
			}
			if data, _ := os.ReadFile(r.Home() + "/.codex/config.toml"); string(data) != "of the person" {
				t.Fatal("local settings changed")
			}
		})
	}
}

func astraPolicy() *protocol.Policy {
	p := personalPolicy("test-model", "low")
	p.Schema = 2
	p.Providers["codex"] = map[protocol.Role]protocol.RoleChoice{protocol.ChatRole: {Model: &protocol.ModelChoice{Provider: "openai", Family: "gpt-astra"}, Effort: "medium"}}
	return p
}

func TestCodexLatestAstraPreflight(t *testing.T) {
	r := codexHere(t, false, "--policy", "--versioned-models")
	r.Job().Policy = astraPolicy()
	r.Job().Role = protocol.ChatRole
	r.Job().NewRun = func() (string, int64) { return "run_latest", 1 }
	var report protocol.Runtime
	r.Job().Report = func(m protocol.Runtime) { report = m }
	if err := r.Verify(); err != nil {
		t.Fatal(err)
	}
	if report.State != "verified" || report.Model != "gpt-6.3-astra" || report.RequestedModel != report.Model || report.Effort != "medium" || report.RequestedEffort != report.Effort {
		t.Fatal(report)
	}
	if _, err := os.Stat(r.Home() + "/.codex/turn-start.json"); !os.IsNotExist(err) {
		t.Fatal("verification sent a turn")
	}
}

func TestRealCodexPersonalPreflight(t *testing.T) {
	if os.Getenv("OUTPOST_TEST_CODEX_PREFERENCES") != "1" {
		t.Skip("isolated installed-client check is opt-in")
	}
	actualHome, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	program, err := exec.LookPath("codex")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		model, effort string
		role          protocol.Role
	}{{"gpt-6.3-astra", "low", protocol.ChatRole}} {
		t.Run(string(tc.role), func(t *testing.T) {
			r := acp.Computer(t, false)
			r.Codex(settings.Kind{ID: "codex", Name: "Codex", Way: settings.WayCodex, Command: []string{program, "app-server"}, On: true}, []string{"CODEX_HOME=" + filepath.Join(actualHome, ".codex")}, codex.Speaks)
			r.Job().Policy = personalPolicy(tc.model, tc.effort)
			r.Job().Role = tc.role
			r.Job().NewRun = func() (string, int64) { return "run_real_preflight", 1 }
			reports := make(chan protocol.Runtime, 2)
			r.Job().Report = func(m protocol.Runtime) {
				select {
				case reports <- m:
				default:
					t.Error("unexpected additional runtime evidence")
				}
			}
			if err := r.Verify(); err != nil {
				t.Fatal(err, r.Logged())
			}
			m := <-reports
			if m.State != "verified" || m.Model != tc.model || m.Effort != tc.effort {
				t.Fatalf("unexpected installed-client runtime: %+v", m)
			}
			t.Logf("Outpost verified %s %s through its real launch and current-runtime preflight without a turn", m.Model, m.Effort)
		})
	}
}

func TestCodexOmitsInvalidRuntimeEvidenceWithoutBreakingLegacy(t *testing.T) {
	r := codexHere(t, false, "--runtime", "--invalid-runtime")
	r.Job().NewRun = func() (string, int64) { return "run_invalid", 1 }
	reports := make(chan protocol.Runtime, 2)
	r.Job().Report = func(m protocol.Runtime) { reports <- m }
	r.Start()
	r.Say("quill say LEGACY_OK")
	r.Answers("LEGACY_OK")
	select {
	case m := <-reports:
		t.Fatalf("unexpected invalid runtime report: %+v", m)
	default:
	}
}

func TestCodexAllowsNativeHelperWithPolicy(t *testing.T) {
	r := codexHere(t, false, "--policy")
	p := personalPolicy("test-model", "low")
	p.Schema = 2
	p.Providers["codex"] = map[protocol.Role]protocol.RoleChoice{protocol.ExecutionRole: {Effort: "low"}}
	r.Job().Policy = p
	r.Job().NewRun = func() (string, int64) { return "run_native", 1 }
	reports := make(chan protocol.Runtime, 8)
	r.Job().Report = func(m protocol.Runtime) { reports <- m }
	r.Start()
	if m := <-reports; m.State != "verified" {
		t.Fatal(m)
	}
	r.Says("yes")
	r.Say("quill helper echo NATIVE_OK")
	r.Answers("NATIVE_OK")
}

func TestCodexDiscoverWithoutThread(t *testing.T) {
	r := codexHere(t, false, "--policy")
	inventory, err := r.Discover()
	if err != nil {
		t.Fatal(err)
	}
	if !inventory.ManualModel || !inventory.ManualEffort || len(inventory.Models) == 0 || inventory.Models[0].ID == "" {
		t.Fatalf("missing model list: %+v", inventory)
	}
	if _, err := os.Stat(r.Home() + "/.codex/thread-start.json"); !os.IsNotExist(err) {
		t.Fatal("discovery opened a thread")
	}
	if _, err := os.Stat(r.Home() + "/.codex/turn-start.json"); !os.IsNotExist(err) {
		t.Fatal("discovery sent a prompt")
	}
}

func TestCodexVersionLabelsReachInventory(t *testing.T) {
	r := codexHere(t, false, "--policy", "--versioned-models")
	got, err := r.Discover()
	if err != nil || len(got.Models) != 4 || got.Check() != nil {
		t.Fatal(got, err)
	}
	for i, want := range []string{"6", "6.3", "6.10", ""} {
		if got.Models[i].Version != want {
			t.Fatal(got.Models[i])
		}
	}
	if got.Models[0].Order != 0 || got.Models[1].Family != "gpt-astra" || got.Models[2].Family != "gpt-sol" || got.Models[3].Order != 0 {
		t.Fatal(got)
	}
}

func TestCodexRefreshAcrossRelease(t *testing.T) {
	r := codexHere(t, false)
	r.EnableTurns()
	r.ReleaseTools("legacy-cron", false) // First marker arrives after the client cached its catalog.
	r.Start()
	r.Say("quill cached before")
	if got := r.Answers("before"); !strings.Contains(got, "cron") || strings.Contains(got, "retry") {
		t.Fatal(got)
	}
	fake.Eventually(t, "first completed", func() bool { return strings.Contains(strings.Join(r.Said(), "\n"), `"state":"completed"`) })
	r.ReleaseTools("once", false)
	r.Say("quill cached after\nquill turns")
	got := r.Answers("after")
	for _, field := range []string{"propose_schedule", "once", "at", "retry", "resume", "2 turns"} {
		if !strings.Contains(got, field) {
			t.Fatal(got)
		}
	}
	if strings.Count(strings.Join(r.Said(), "\n"), `"delivery":"delivery-2"`) != 1 {
		t.Fatal(r.Said())
	}
}

func TestOtherToolsAndNoSessionOfCodex(t *testing.T) {
	r := codexHere(t, false)
	r.EnableTurns()
	r.ReleaseTools("cron", false)
	r.Start()
	r.Say("quill cached before")
	r.Answers("before")
	fake.Eventually(t, "the first turn is over", func() bool { return strings.Contains(strings.Join(r.Said(), "\n"), `"state":"completed"`) })
	os.RemoveAll(filepath.Join(r.Home(), ".codex", "sessions"))
	r.ReleaseTools("once", false)
	r.Say("quill cached after\nquill turns")
	if got := r.Answers("after"); !strings.Contains(got, "retry") || !strings.Contains(got, "1 turns") {
		t.Error(got)
	}
}
