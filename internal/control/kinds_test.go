package control_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/fake"
	"github.com/oknormal/cloudready-outpost/internal/link"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

// adds puts an agent on the list that nobody knows.
func (r *trial) adds(name string, change func(*settings.Kind)) {
	r.t.Helper()
	program, err := os.Executable()
	if err != nil {
		r.t.Fatal(err)
	}
	k, err := r.store.NewKind(name, settings.WayACP, []string{program, "--acp"}, "", "/")
	if err != nil {
		r.t.Fatal(err)
	}
	if change != nil {
		change(&k)
	}
	if _, err := r.store.ChangeKinds(func(all []settings.Kind) ([]settings.Kind, error) { return append(all, k), nil }); err != nil {
		r.t.Fatal(err)
	}
}

func startOf(n int, agent string) protocol.Start {
	m := start(n)
	m.Agent = agent
	return m
}

// advertisedKinds is the most recent list CloudReady received.
func (r *trial) advertisedKinds() []protocol.Kind {
	hello, since := r.server.Now()
	last := hello.Kinds
	for _, m := range since {
		if m, ok := m.(protocol.Kinds); ok {
			last = m.Kinds
		}
	}
	return last
}

// kinds is what CloudReady knows now, in short.
func (r *trial) kinds() string {
	said := []string{}
	for _, k := range r.advertisedKinds() {
		one := k.ID + " " + string(k.State)
		if k.First {
			one += " first"
		}
		if k.Resets != "" {
			one += " resets"
		}
		said = append(said, one)
	}
	return strings.Join(said, ", ")
}

func init() { fake.Everywhere() }

func (r *trial) knowsKinds(want string) {
	r.t.Helper()
	fake.Eventually(r.t, "CloudReady knows "+want, func() bool { return r.kinds() == want })
}

func allows(s *settings.Settings) {
	p := &s.Permissions
	p.Edit, p.Commands, p.Commit, p.PullRequest, p.PushMain, p.Deploy = protocol.Allow, protocol.Allow, protocol.Allow, protocol.Allow, protocol.Allow, protocol.Allow
}

func TestOneOfSeveralAgents(t *testing.T) {
	fake.Holds(t)
	r := set(t, allows)
	r.server.Connected(1)
	r.knowsKinds("claude-code ready first")
	r.adds("Quill", nil)
	r.adds("Off", func(k *settings.Kind) { k.On = false })
	r.Reload()
	r.knowsKinds("claude-code ready first, quill ready")
	if n := len(r.server.Hellos()); n != 1 {
		t.Errorf("it connected %d times", n)
	}

	r.server.Send(startOf(1, "quill"))
	r.states("start_1", "starting running")
	job := r.runner.Agent(t, 1).Job
	if job.Kind.ID != "quill" || job.Kind.Command[1] != "--acp" {
		t.Errorf("%+v", job.Kind)
	}
	r.server.Send(startOf(2, ""))
	r.states("start_2", "starting running")
	if job := r.runner.Agent(t, 2).Job; job.Kind.ID != protocol.ClaudeCode {
		t.Errorf("%+v", job.Kind)
	}
	for i, id := range []string{"off", "nobody"} {
		one := fmt.Sprintf("start_%d", i+3)
		r.server.Send(startOf(i+3, id))
		r.states(one, "failed:no-agent")
	}
	for _, m := range r.server.Got() {
		if m, ok := m.(protocol.Agent); ok && m.Agent != map[string]string{"start_1": "quill", "start_2": "claude-code", "start_3": "off", "start_4": "nobody"}[m.Start] {
			t.Errorf("%+v", m)
		}
	}
	// The command stays here
	for _, h := range r.server.Got() {
		if data, _ := protocol.Write(h, protocol.Version); strings.Contains(string(data), "--acp") {
			t.Errorf("CloudReady got the command: %s", data)
		}
	}
}

// The whole table is in agents.TestKeeps.
func TestAnAddedAgentThatCantBeHeld(t *testing.T) {
	fake.Holds(t)
	for name, change := range map[protocol.Asked]func(*protocol.Permissions){
		protocol.AskedEdit: func(p *protocol.Permissions) { p.Edit = protocol.Ask }, protocol.AskedCommands: func(p *protocol.Permissions) { p.Commands = protocol.Never },
		protocol.AskedCommit: func(p *protocol.Permissions) { p.Commit = protocol.Ask }, protocol.AskedPullRequest: func(p *protocol.Permissions) { p.PullRequest = protocol.Ask },
		protocol.AskedPushMain: func(p *protocol.Permissions) { p.PushMain = protocol.Never }, protocol.AskedDeploy: func(p *protocol.Permissions) { p.Deploy = protocol.Ask },
	} {
		t.Run(string(name), func(t *testing.T) {
			r := set(t, func(s *settings.Settings) { allows(s); change(&s.Permissions); s.Sandbox = protocol.SandboxOff })
			r.adds("Quill", nil)
			r.server.Connected(1)
			r.server.Send(startOf(1, "quill"))
			r.states("start_1", "failed:cant-keep")
			i := slices.IndexFunc(r.server.Got(), func(m protocol.FromComputer) bool { a, ok := m.(protocol.Agent); return ok && a.Permission == name })
			if i < 0 || r.runner.Count() > 0 {
				t.Errorf("%d %+v", r.runner.Count(), r.server.Got())
			}
			r.server.Send(startOf(2, protocol.ClaudeCode))
			r.states("start_2", "starting running")
		})
	}
}

func TestAPermissionThatIsTakenWhileTheChatWaits(t *testing.T) {
	fake.Holds(t)
	r := set(t, func(s *settings.Settings) { allows(s); waiting(s) })
	r.adds("Quill", nil)
	r.server.Connected(1)
	r.server.Send(startOf(1, "quill"))
	r.states("start_1", "waiting")
	r.change(func(s *settings.Settings) { s.Permissions.Edit = protocol.Ask })
	r.Decide("start_1", true)
	r.states("start_1", "waiting failed:cant-keep")
}

func TestHowTheAgentsAre(t *testing.T) {
	r := &trial{}
	gone := make(chan error, 1)
	gone <- nil
	r.look = func(_ context.Context, k settings.Kind) (string, error) {
		if k.ID != "quill" {
			return "1.2.3", nil
		}
		err := <-gone
		gone <- err
		return "", err
	}
	r.set(t, allows)
	r.adds("Quill", nil)
	r.Reload()
	r.server.Connected(1)
	r.knowsKinds("claude-code ready first, quill ready")
	fake.Eventually(t, "the version", func() bool {
		return slices.ContainsFunc(r.server.Hellos(), func(h protocol.Hello) bool { return h.Kinds[0].Version == "1.2.3" }) || slices.ContainsFunc(r.server.Got(), func(m protocol.FromComputer) bool {
			k, ok := m.(protocol.Kinds)
			return ok && k.Kinds[0].Version == "1.2.3"
		})
	})
	// It is at its limit, and goes on
	r.server.Send(startOf(1, ""))
	claude := r.runner.Agent(t, 1)
	over := claude.Host.Needs(protocol.UsageLimit, time.Now().Add(time.Hour))
	r.knowsKinds("claude-code limit first resets, quill ready")
	over()
	r.knowsKinds("claude-code ready first, quill ready")
	// What it said about it is one line, and not too long
	claude.Host.Needs(protocol.TurnFailed, time.Time{}, "The model\n is \x1b[31mbusy ", strings.Repeat("é", 400))()
	fake.Eventually(t, "what it said", func() bool {
		return slices.ContainsFunc(r.server.Got(), func(m protocol.FromComputer) bool {
			n, ok := m.(protocol.Needs)
			return ok && strings.HasPrefix(n.Says, "The model is [31mbusy éé") && strings.HasSuffix(n.Says, "é…") && len([]rune(n.Says)) == protocol.MaxSays
		})
	})
	// One that is stopped at its limit says nothing about the limit
	claude.Host.Needs(protocol.UsageLimit, time.Time{})
	r.knowsKinds("claude-code limit first, quill ready")
	r.server.Send(protocol.Stop{Start: "start_1"})
	r.states("start_1", "starting running stopped")
	r.knowsKinds("claude-code limit first, quill ready")
	r.server.Send(startOf(2, ""))
	r.runner.Agent(t, 2).End(&agents.Failure{Reason: protocol.NotLoggedIn, Err: errors.New("nobody is")})
	r.states("start_2", "starting running failed:not-logged-in")
	r.knowsKinds("claude-code login first, quill ready")
	r.server.Send(startOf(3, "")) // somebody logged in since
	r.states("start_3", "starting running")
	r.knowsKinds("claude-code ready first, quill ready")
	// Its program is gone
	<-gone
	gone <- errors.New("it is gone")
	r.store.ChangeKinds(func(all []settings.Kind) ([]settings.Kind, error) {
		all[1].Command = append(all[1].Command, "x")
		return all, nil
	})
	r.Reload()
	r.knowsKinds("claude-code ready first, quill failed")
}

func TestABrokenListOfAgents(t *testing.T) {
	r := set(t, nil)
	r.server.Connected(1)
	if err := os.WriteFile(filepath.Join(r.store.Folder, "agents.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	r.server.Send(start(1))
	r.states("start_1", "failed:other")
	if broken := r.Look().Broken; !strings.Contains(broken, "agents.json") {
		t.Error(broken)
	}
}

// One of someone else ends when who runs the computer changes what it is held to. Claude Code asks Outpost each time, so it goes on.
func TestAnAddedAgentOfSomeoneElseStops(t *testing.T) {
	fake.Holds(t)
	for what, change := range map[string]func(*trial){
		"edits are asked about": func(r *trial) { r.change(func(s *settings.Settings) { s.Permissions.Edit = protocol.Ask }) },
		"nothing may change":    func(r *trial) { r.change(func(s *settings.Settings) { s.Permissions.Edit = protocol.Never }) },
		"no commands":           func(r *trial) { r.change(func(s *settings.Settings) { s.Permissions.Commands = protocol.Never }) },
		"it is off":             func(r *trial) { r.quill(func(k *settings.Kind) { k.On = false }) },
	} {
		t.Run(what, func(t *testing.T) {
			r := set(t, func(s *settings.Settings) { sharing(s); allows(s) })
			r.adds("Quill", nil)
			r.server.Connected(1)
			for i, agent := range []string{"quill", protocol.ClaudeCode} {
				m := ofNora(i + 1)
				m.Agent = agent
				r.server.Send(m)
				r.states(m.Start, "starting running")
			}
			r.server.Send(startOf(3, "quill"))
			r.states("start_3", "starting running")
			change(r)
			r.Reload()
			fake.Eventually(t, "it stops", func() bool { return len(r.Look().Agents) == 2 })
			fake.Never(t, "another one stops", func() bool { return len(r.Look().Agents) != 2 })
			r.states("start_1", "starting running stopped")
		})
	}
}

func TestSharedOutpostAdvertisesAndStartsAllEnabledAgents(t *testing.T) {
	fake.Holds(t)
	r := set(t, func(s *settings.Settings) { sharing(s); allows(s) })
	r.adds("Quill", func(k *settings.Kind) { k.Others = false }) // saved as private by an older release
	r.server.Connected(1)
	r.Reload()
	r.knowsKinds("claude-code ready first, quill ready")
	if kinds := r.advertisedKinds(); !kinds[0].Others || !kinds[1].Others {
		t.Fatalf("advertised kinds: %+v", kinds)
	}
	m := ofNora(1)
	m.Agent = "quill"
	r.server.Send(m)
	r.states("start_1", "starting running")
}

func (r *trial) quill(change func(*settings.Kind)) {
	if _, err := r.store.ChangeKinds(func(all []settings.Kind) ([]settings.Kind, error) { change(&all[1]); return all, nil }); err != nil {
		r.t.Fatal(err)
	}
}

func TestWhatChangesWhileItConnects(t *testing.T) {
	r := &trial{}
	var updated atomic.Bool
	looked := make(chan bool, 10)
	r.look = func(context.Context, settings.Kind) (string, error) {
		defer func() { looked <- updated.Load() }()
		if updated.Load() {
			return "", &agents.Failure{Reason: protocol.NotLoggedIn, Err: errors.New("nobody is")}
		}
		return "1.2.3", nil
	}
	r.set(t, allows)
	r.server.Connected(1)
	<-looked
	r.knowsKinds("claude-code ready first")
	r.Changed(link.Status{State: link.Connecting}) // the hello is on its way, and has nothing about it
	updated.Store(true)
	r.LookAgain()
	for !<-looked {
	}
	fake.Eventually(t, "it knows itself", func() bool { return r.Look().Kinds[0].State == protocol.NeedsLogin })
	r.Changed(link.Status{State: link.Connected})
	r.knowsKinds("claude-code login first")
}

func TestNoEnabledAgentDoesNotFallBackToClaude(t *testing.T) {
	r := set(t, func(s *settings.Settings) { allows(s); s.Sandbox = protocol.SandboxOff })
	r.server.Connected(1)
	if err := r.ChangeKind(protocol.ClaudeCode, settings.TurnOff, "test"); err != nil {
		t.Fatal(err)
	}
	r.knowsKinds("")
	r.server.Send(startOf(1, ""))
	r.states("start_1", "failed:no-agent")
	r.adds("Quill", nil)
	r.Reload()
	r.knowsKinds("quill ready first")
	r.server.Send(startOf(2, ""))
	r.states("start_2", "starting running")
	if job := r.runner.Agent(t, 1).Job; job.Kind.ID != "quill" {
		t.Fatalf("default did not use chosen agent: %+v", job.Kind)
	}
}
