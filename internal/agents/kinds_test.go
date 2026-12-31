package agents

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

func init() {
	Tried[Place{runtime.GOOS, false}], Tried[Place{runtime.GOOS, true}] = true, true
}

// The table of what holds a permission for an agent that Outpost has no code for. `asks` says that its own question is all that does.
func TestKeeps(t *testing.T) {
	const starts, asks = true, false
	for _, c := range []struct {
		of               protocol.Asked
		is               protocol.Permission
		sandboxed, alone bool
	}{
		{protocol.AskedEdit, protocol.Never, starts, asks},
		{protocol.AskedEdit, protocol.Ask, asks, asks},
		{protocol.AskedCommands, protocol.Ask, starts, asks},
		{protocol.AskedCommands, protocol.Never, asks, asks},
		{protocol.AskedCommit, protocol.Ask, starts, asks},
		{protocol.AskedCommit, protocol.Never, starts, asks},
		{protocol.AskedPullRequest, protocol.Ask, starts, asks},
		{protocol.AskedPullRequest, protocol.Never, starts, asks},
		{protocol.AskedPushMain, protocol.Ask, starts, asks},
		{protocol.AskedPushMain, protocol.Never, starts, asks},
		{protocol.AskedDeploy, protocol.Ask, starts, asks},
		{protocol.AskedDeploy, protocol.Never, starts, asks},
	} {
		s := settings.Defaults()
		p := &s.Permissions
		all := map[protocol.Asked]*protocol.Permission{protocol.AskedEdit: &p.Edit, protocol.AskedCommands: &p.Commands, protocol.AskedCommit: &p.Commit,
			protocol.AskedPullRequest: &p.PullRequest, protocol.AskedPushMain: &p.PushMain, protocol.AskedDeploy: &p.Deploy}
		for _, one := range all {
			*one = protocol.Allow
		}
		for _, can := range []protocol.Could{protocol.Does, protocol.Doesnt, protocol.Untried} {
			kind := settings.Kind{ID: "quill", Name: "Quill", Way: settings.WayACP, Can: protocol.Can{Asks: can}}
			for sandbox, holds := range map[protocol.Sandbox]bool{protocol.SandboxOn: c.sandboxed, protocol.SandboxOff: c.alone, protocol.SandboxNone: c.alone} {
				if runtime.GOOS == "darwin" && sandbox == protocol.SandboxOn { // see TestWhereAddedAgentsRun
					continue
				}
				*all[c.of] = protocol.Allow
				if f := Keeps(kind, s, sandbox, ""); f != nil {
					t.Errorf("all is allowed, sandbox %s, asks %s: %v", sandbox, can, f)
				}
				*all[c.of] = c.is
				f := Keeps(kind, s, sandbox, "")
				if (f == nil) != (holds || can == protocol.Does) || f != nil && (f.Reason != protocol.CantKeep || f.Permission != c.of) {
					t.Errorf("%s is %s, sandbox %s, asks %s: %v", c.of, c.is, sandbox, can, f)
				}
				if f := Keeps(settings.Kind{ID: protocol.ClaudeCode, Way: settings.WayOwn}, s, sandbox, ""); f != nil {
					t.Error(f)
				}
				if f := Keeps(kind, s, sandbox, "Nora"); sandbox != protocol.SandboxOn && (f == nil || f.Reason != protocol.NoSandbox) {
					t.Errorf("one of somebody else starts without the sandbox: %v", f)
				}
			}
		}
	}
}

func TestWhereAddedAgentsRun(t *testing.T) {
	was := Tried
	defer func() { Tried = was }()
	kind := settings.Kind{ID: "quill", Name: "Quill", Way: settings.WayACP, Can: protocol.Can{Asks: protocol.Does}}
	for _, way := range []settings.Way{settings.WayACP, settings.WayCodex, settings.WayReplies} {
		kind.Way = way
		Tried = was
		if f := Keeps(kind, settings.Defaults(), protocol.SandboxOn, ""); (f != nil) != (runtime.GOOS == "darwin") || f != nil && f.Reason != protocol.NoSandbox {
			t.Errorf("%s in the sandbox: %v", way, f)
		}
		Tried = nil
		if f := Keeps(kind, settings.Defaults(), protocol.SandboxOff, ""); f == nil || f.Reason != protocol.Other {
			t.Errorf("%s where nobody tried it: %v", way, f)
		}
	}
}

// Its question is worth nothing for a command that a file of the person lets through.
func TestKeepsWithRulesOfThePerson(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	if err := os.MkdirAll(filepath.Join(home, ".codex", "rules"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".codex", "rules", "default.rules"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	codex := settings.Kind{ID: "codex", Name: "Codex", Way: settings.WayCodex, Command: []string{"/x/codex", "app-server"}, Can: protocol.Can{Asks: protocol.Does}}
	s := settings.Defaults()
	s.Permissions = protocol.Permissions{Edit: protocol.Ask, Commands: protocol.Allow, Commit: protocol.Allow, PullRequest: protocol.Allow, PushMain: protocol.Allow, Deploy: protocol.Allow}
	if f := Keeps(codex, s, protocol.SandboxOff, ""); f != nil {
		t.Error("only edits are asked about, which has nothing to do with it:", f)
	}
	s.Permissions.Commands = protocol.Ask
	if f := Keeps(codex, s, protocol.SandboxOff, ""); f == nil || f.Reason != protocol.CantKeep || f.Permission != protocol.AskedCommands {
		t.Error(f)
	}
	if f := Keeps(codex, s, protocol.SandboxOn, ""); f != nil && runtime.GOOS != "darwin" {
		t.Error("the sandbox asks:", f)
	}
}

func TestRoutingRequiresAnAgentIdentity(t *testing.T) {
	claude, codex := &None{}, &None{}
	kinds := Kinds{Own: map[string]Runner{protocol.ClaudeCode: claude}, Ways: map[settings.Way]Runner{settings.WayCodex: codex}}
	for _, kind := range []settings.Kind{{}, {Way: settings.WayCodex}} {
		if _, err := kinds.of(Job{Kind: kind}); err == nil {
			t.Fatal("an unidentified job was routed to an agent")
		}
	}
	for _, kind := range []settings.Kind{{ID: protocol.ClaudeCode, Way: settings.WayOwn}, {ID: "codex", Way: settings.WayCodex}} {
		if _, err := kinds.of(Job{Kind: kind}); err != nil {
			t.Fatal("explicit agent lost its route:", err)
		}
	}
}

func TestPolicyGateUsesTheActualAdapterAndKeepsHelperConstraints(t *testing.T) {
	p := &protocol.Policy{Schema: 2, Revision: 1, Blocks: []protocol.ModelBlock{{Kind: "family", ID: "gpt-6.2"}}, Providers: map[string]map[protocol.Role]protocol.RoleChoice{"codex": {protocol.ExecutionRole: {Effort: "high"}}}}
	kinds := Kinds{Own: map[string]Runner{"claude-code": None{}}, Ways: map[settings.Way]Runner{settings.WayACP: None{}, settings.WayCodex: None{}}}
	job := Job{Kind: settings.Kind{ID: "claude-code", Way: settings.WayOwn}, Policy: p}
	if _, err := kinds.of(job); err != nil {
		t.Fatal("foreign choice blocked the built-in adapter", err)
	}
	job.Kind.Way = settings.WayACP
	if _, err := kinds.of(job); err == nil {
		t.Fatal("lookalike command bypassed verification")
	}
	choiceOnly := Job{Kind: job.Kind, Policy: &protocol.Policy{Schema: 2, Providers: map[string]map[protocol.Role]protocol.RoleChoice{"claude-code": {protocol.ExecutionRole: {Effort: "high"}}}}}
	if _, err := kinds.of(choiceOnly); err == nil {
		t.Fatal("lookalike command dropped its explicit role choice")
	}

	job.Kind.ID, job.Kind.Way = "codex", settings.WayCodex
	job.Role = protocol.ExecutionRole
	var report protocol.Runtime
	job.Report = func(r protocol.Runtime) { report = r }
	if _, err := kinds.of(job); err == nil {
		t.Fatal("an unverified helper bypassed its policy")
	}
	if report.State != "unsupported" || !strings.Contains(report.Detail, "gpt-6.2") || !strings.Contains(report.Detail, "execution model or effort") {
		t.Fatal("lost actionable policy conflict", report)
	}
	if !p.Blocked("gpt-6.2-fast") || len(p.Blocks) != 1 || p.Providers["codex"][protocol.ExecutionRole].Effort != "high" {
		t.Fatal("ancestor changed its helper's policy")
	}
}
