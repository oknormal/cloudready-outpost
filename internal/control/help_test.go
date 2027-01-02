package control_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/fake"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

// helped is one that helps, and how it ends.
type helped struct {
	ctx    context.Context
	job    agents.Job
	host   agents.Host
	prompt string
	end    chan any // a text or an error
}

func (r *trial) helps() chan *helped {
	came := make(chan *helped, 5)
	r.runner.Helps(func(ctx context.Context, job agents.Job, host agents.Host, prompt string) (string, error) {
		h := &helped{ctx, job, host, prompt, make(chan any, 1)}
		came <- h
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case is := <-h.end:
			if err, ok := is.(error); ok {
				return "", err
			}
			return is.(string), nil
		}
	})
	return came
}

type answered struct {
	text string
	err  error
}

func help(a *fake.Agent, ctx context.Context, id, folder string) chan answered {
	is := make(chan answered, 1)
	go func() {
		text, err := a.Host.Help(ctx, id, "Look at it", folder)
		is <- answered{text, err}
	}()
	return is
}

func onLinux(t *testing.T) {
	fake.Holds(t)
}

func TestAnAgentHasAnotherOneHelp(t *testing.T) {
	onLinux(t)
	r := set(t, func(s *settings.Settings) {
		allows(s)
		s.AgentLimit = 2
		s.Permissions.Deploy = protocol.Ask
		s.Sandbox = protocol.SandboxOn
	})
	r.adds("Quill", nil)
	r.adds("Off", func(k *settings.Kind) { k.On = false })
	came := r.helps()
	r.server.Connected(1)
	r.server.Send(startOf(1, ""))
	claude := r.runner.Agent(t, 1)
	if all := claude.Host.Helpers(); len(all) != 1 || all[0].ID != "quill" {
		t.Fatalf("%+v", all)
	}
	is := help(claude, t.Context(), "quill", claude.Job.Folder)
	h := <-came
	if h.prompt != "Look at it" || h.job.Kind.ID != "quill" || h.job.Helps != "Claude Code" || h.job.Address != "" || h.job.Folder != claude.Job.Folder || h.job.Sandbox != claude.Job.Sandbox ||
		h.job.Settings.Permissions != claude.Job.Settings.Permissions || h.job.By != "" {
		t.Errorf("%+v", h)
	}
	// What it asks comes up in the chat of the other one, with its name
	q, said := r.asked("npm run deploy", func() (agents.Answer, error) {
		return h.host.Ask(t.Context(), protocol.AskedDeploy, "npm run deploy", h.job.Folder)
	})
	if q.Agent != "quill" || q.Start != "start_1" {
		t.Errorf("%+v", q)
	}
	r.server.Send(protocol.Answer{Request: q.Request, Allow: true})
	if s := <-said; !s.Allow {
		t.Error("the answer didn't come back")
	}
	if q, _ := r.asked("npm publish", func() (agents.Answer, error) {
		return claude.Host.Ask(t.Context(), protocol.AskedDeploy, "npm publish", h.job.Folder)
	}); q.Agent != "" {
		t.Errorf("%+v", q)
	}
	// It counts, and it keeps Outpost from an update
	if busy, _, _ := r.Busy(); !busy || strings.Join(r.Look().Agents[0].Helpers, " ") != "Quill" {
		t.Error("nobody sees it")
	}
	r.server.Send(startOf(2, ""))
	r.states("start_2", "failed:too-many")
	// It has no chat, no key and no helpers
	if _, err := h.host.NewKey(t.Context()); err == nil || len(h.host.Helpers()) > 0 {
		t.Error("it has more than it should")
	}
	if _, err := h.host.Help(t.Context(), protocol.ClaudeCode, "x", h.job.Folder); err == nil {
		t.Error("it has help itself")
	}
	h.end <- "It is fine"
	if a := <-is; a.err != nil || a.text != "It is fine" {
		t.Error(a)
	}
	if len(r.Look().Agents[0].Helpers) != 0 {
		t.Error("it is still there")
	}
	for id, part := range map[string]string{"off": "isn't turned on", "nobody": "isn't turned on", protocol.ClaudeCode: "what you are yourself"} {
		if a := <-help(claude, t.Context(), id, h.job.Folder); a.err == nil || !strings.Contains(a.err.Error(), part) {
			t.Error(id, a)
		}
	}
}

func TestAHelperThatCant(t *testing.T) {
	onLinux(t)
	r := set(t, func(s *settings.Settings) { allows(s); s.AgentLimit = 2 })
	r.adds("Quill", nil)
	came := r.helps()
	r.server.Connected(1)
	r.server.Send(startOf(1, ""))
	claude := r.runner.Agent(t, 1)
	ask := func(is any) string {
		t.Helper()
		answer := help(claude, t.Context(), "quill", claude.Job.Folder)
		(<-came).end <- is
		a := <-answer
		if a.err == nil {
			t.Fatal(a.text)
		}
		return a.err.Error()
	}
	if said := ask(&agents.Said{Text: "The model\nis busy"}); !strings.Contains(said, "It said: The model is busy. Do it yourself") {
		t.Error(said)
	}
	if said := ask(errors.New("/home/of/somebody")); strings.Contains(said, "somebody") { // that is for the log
		t.Error(said)
	}
	if said := ask(&agents.Failure{Reason: protocol.NotLoggedIn, Err: errors.New("nobody is")}); !strings.Contains(said, "isn't logged in") {
		t.Error(said)
	}
	r.knowsKinds("claude-code ready first, quill login")
	answer := help(claude, t.Context(), "quill", claude.Job.Folder) // somebody logged in since
	(<-came).end <- "Fine"
	<-answer
	r.knowsKinds("claude-code ready first, quill ready")
	if said := ask(&agents.Failure{Reason: protocol.Limit, Err: errors.New("429")}); !strings.Contains(said, "usage limit") {
		t.Error(said)
	}
	r.knowsKinds("claude-code ready first, quill limit")
	if a := <-help(claude, t.Context(), "quill", claude.Job.Folder); a.err == nil || !strings.Contains(a.err.Error(), "usage limit") { // it isn't started for that
		t.Error(a)
	}
	r.server.Send(startOf(2, ""))
	r.states("start_2", "starting running")
	r.adds("Reed", nil)
	r.Reload()
	if a := <-help(claude, t.Context(), "reed", claude.Job.Folder); a.err == nil || !strings.Contains(a.err.Error(), "as many agents") {
		t.Error(a)
	}
}

// It is held to what the one that asks was started with, also when the settings allow more by now.
func TestAHelperIsHeldToTheSame(t *testing.T) {
	onLinux(t)
	r := set(t, func(s *settings.Settings) {
		allows(s)
		s.Permissions.Edit = protocol.Ask
		s.Sandbox = protocol.SandboxOff
	})
	r.adds("Quill", nil)
	r.helps()
	r.server.Connected(1)
	r.server.Send(startOf(1, ""))
	claude := r.runner.Agent(t, 1)
	r.change(func(s *settings.Settings) { s.Permissions.Edit = protocol.Allow })
	r.Reload()
	if a := <-help(claude, t.Context(), "quill", claude.Job.Folder); a.err == nil || !strings.Contains(a.err.Error(), "can't be held") {
		t.Error(a)
	}
	if all := claude.Host.Helpers(); len(all) != 0 {
		t.Error(all)
	}
}

// One that starts after "Files" went from Allow to Ask has Ask, so nothing has to end it.
func TestAHelperAfterAChange(t *testing.T) {
	onLinux(t)
	r := set(t, func(s *settings.Settings) { sharing(s); allows(s) })
	r.adds("Quill", func(k *settings.Kind) { k.Can.Asks = protocol.Does })
	came := r.helps()
	r.server.Connected(1)
	r.server.Send(ofNora(1))
	hers := r.runner.Agent(t, 1)
	r.change(func(s *settings.Settings) { s.Permissions.Edit = protocol.Ask })
	r.Reload()
	fake.Eventually(t, "it counts", func() bool { return hers.Host.May().Permissions.Edit == protocol.Ask })
	is := help(hers, t.Context(), "quill", hers.Job.Folder)
	h := <-came
	r.change(func(s *settings.Settings) { s.AgentLimit = 7 })
	r.Reload()
	fake.Eventually(t, "the limit counts", func() bool { return r.Look().Settings.AgentLimit == 7 })
	if h.ctx.Err() != nil {
		t.Error("it was ended by a change of the agent limit")
	}
	h.end <- "It is fine"
	if said := <-is; said.err != nil {
		t.Error(said.err)
	}
}

func TestAHelperEnds(t *testing.T) {
	onLinux(t)
	over := func(h *helped) bool {
		select {
		case <-h.ctx.Done():
			return true
		case <-time.After(10 * time.Second):
			return false
		}
	}
	r := set(t, func(s *settings.Settings) { sharing(s); allows(s) })
	r.adds("Quill", nil)
	r.adds("Reed", nil)
	came := r.helps()
	r.server.Connected(1)
	r.server.Send(startOf(1, ""))
	claude := r.runner.Agent(t, 1)
	ctx, back := context.WithCancel(t.Context())
	is := help(claude, ctx, "quill", claude.Job.Folder)
	h := <-came
	back() // the agent took it back
	if a := <-is; !over(h) || a.err == nil {
		t.Error("it goes on")
	}
	is = help(claude, t.Context(), "quill", claude.Job.Folder)
	h = <-came
	r.server.Send(protocol.Stop{Start: "start_1"})
	if a := <-is; !over(h) || a.err == nil {
		t.Error("it goes on without the one that asked")
	}
	// One that does something for an agent of someone else ends when it is turned off, and that agent goes on
	r.server.Send(ofNora(2))
	hers := r.runner.Agent(t, 2)
	if all := hers.Host.Helpers(); len(all) != 2 || all[0].ID != "quill" || all[1].ID != "reed" {
		t.Errorf("%+v", all)
	}
	is = help(hers, t.Context(), "quill", hers.Job.Folder)
	h = <-came
	if h.job.By == "" {
		t.Error("nobody knows whose it is")
	}
	r.quill(func(k *settings.Kind) { k.On = false })
	r.Reload()
	if a := <-is; !over(h) || a.err == nil {
		t.Error("it goes on for others")
	}
	if len(r.Look().Agents) != 1 {
		t.Error(r.Look().Agents)
	}
}

func TestHelpersStayStatelessEvenWithPolicy(t *testing.T) {
	onLinux(t)
	r := set(t, func(s *settings.Settings) { allows(s); s.Sandbox = protocol.SandboxOff; s.AgentLimit = 4 })
	r.adds("Quill", nil)
	came := r.helps()
	r.server.Connected(1)
	choice := protocol.RoleChoice{Model: &protocol.ModelChoice{ID: "test-model"}, Effort: "low"}
	policy := &protocol.Policy{Revision: 7, Roles: protocol.RoleChoices{Chat: choice, Planning: choice, Execution: choice}, Providers: map[string]map[protocol.Role]protocol.RoleChoice{}, Blocks: []protocol.ModelBlock{{Kind: "family", ID: "blocked-model"}}}
	start := startOf(1, "")
	start.Policy = policy
	start.By = fake.Runs
	start.Own = true
	start.Role = protocol.ChatRole
	r.Received(start)
	root := r.runner.Agent(t, 1)
	// Same-agent delegation is not allowed even with a policy.
	if a := <-help(root, t.Context(), root.Job.Kind.ID, root.Job.Folder); a.err == nil || !strings.Contains(a.err.Error(), "what you are yourself") {
		t.Fatalf("expected same-agent rejection, got %+v", a)
	}
	// Cross-agent helper runs cleanly without CloudReady tools, policy, or nested helpers.
	is := help(root, t.Context(), "quill", root.Job.Folder)
	child := <-came
	if child.job.Policy != nil || child.job.Tools != nil || child.job.Address != "" || len(child.host.Helpers()) != 0 {
		t.Fatalf("helper received chat policy or bridge: %+v", child.job)
	}
	child.end <- "Review done"
	if got := <-is; got.err != nil || got.text != "Review done" {
		t.Fatalf("unexpected helper answer: %+v", got)
	}
}

func TestRoomFromAHelperIsSaid(t *testing.T) {
	onLinux(t)
	r := set(t, func(s *settings.Settings) { allows(s); s.AgentLimit = 2; s.Sandbox = protocol.SandboxOn })
	r.adds("Quill", nil)
	came := r.helps()
	r.server.Connected(1)
	r.server.Send(startOf(1, ""))
	claude := r.runner.Agent(t, 1)
	kinds := func() (n int) {
		for _, m := range r.server.Got() {
			if _, ok := m.(protocol.Kinds); ok {
				n++
			}
		}
		return n
	}
	for _, refused := range []bool{false, true} {
		is := help(claude, t.Context(), "quill", claude.Job.Folder)
		h := <-came
		if refused {
			r.server.Send(startOf(2, ""))
			r.states("start_2", "failed:too-many")
		}
		before := kinds()
		h.end <- "It is fine"
		<-is
		if refused {
			fake.Eventually(t, "CloudReady hears that there is room", func() bool { return kinds() == before+1 })
		} else if time.Sleep(100 * time.Millisecond); kinds() != before {
			t.Error("it heard of room that nobody waits for")
		}
	}
}
