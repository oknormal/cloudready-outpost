package control_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/ask"
	"github.com/oknormal/cloudready-outpost/internal/fake"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

func has(t *testing.T, text string, lines ...string) {
	t.Helper()
	for _, line := range lines {
		if !strings.Contains(text, line) {
			t.Errorf("%q isn't in\n%s", line, text)
		}
	}
}

func TestAnAgentOfThePersonSeesTheSettings(t *testing.T) {
	onLinux(t)
	r := set(t, func(s *settings.Settings) {
		sharing(s)
		s.Sandbox, s.Permissions.Internet, s.Websites = protocol.SandboxOn, protocol.Listed, []string{"example.com", "registry.npmjs.org"}
		home, _ := filepath.EvalSymlinks(os.Getenv("HOME"))
		os.Mkdir(filepath.Join(home, ".aws"), 0o700)
		s.Logins = []string{filepath.Join(home, ".aws")}
		s.Browser = settings.Browser{Use: protocol.Never, Preferred: settings.Headless, Other: "Start my own with the secret profile"}
	})
	r.adds("Quill", nil)
	came := r.helps()
	r.server.Connected(1)
	r.server.Send(startOf(1, ""))
	mine := r.runner.Agent(t, 1)
	text, err := mine.Host.(agents.Proposing).Settings()
	if err != nil {
		t.Fatal(err)
	}
	has(t, text,
		"  push-main: ask. Push to main or master, and merge. Can be allow, ask, never\n",
		"  deploy: ask. Deploy or publish. Can be ask, never\n", // a login is open
		"  others-deploy: runner. Agents of others: deploy or publish. Only the person changes it. Change it in the window or with outpost permissions --others-deploy\n",
		"  sandbox: on. Only the person changes it. Change it in the window or with outpost permissions --sandbox\n",
		"  internet: listed. Agent's internet, such as for packages and GitHub. Can be allow, listed, never\n",
		"  websites: example.com, registry.npmjs.org. ",
		"  browser-internet: ask. Browser that agents can open: public internet. Can be never, ask\n",
		"  preferred-browser: headless. Preferred browser. Nothing else now: it doesn't count while agent-browser is never\n",
		"  agent-limit: 6. ",
		"  agents: claude-code (the default), quill. Those that are turned on. Only the person changes it. Change it in the window or with outpost agents\n",
		"  logins: AWS. Logins for deploying that agents can read. Only the person changes it with outpost logins\n")
	for _, private := range []string{"secret profile", ".aws", "Nora", "graphics", "You started with"} {
		if strings.Contains(text, private) {
			t.Errorf("%q is in\n%s", private, text)
		}
	}

	r.change(func(s *settings.Settings) { s.Permissions.PushMain = protocol.Allow })
	r.Reload()
	r.server.Connected(2)
	text, err = mine.Host.(agents.Proposing).Settings()
	if err != nil {
		t.Fatal(err)
	}
	has(t, text, "push-main: allow", "You started with earlier settings, and keep them until the person restarts you: push-main ask")

	// The host of a helper is that of the agent that asked, and says no for itself
	deploy := []settings.Wanted{{Setting: "deploy", Value: "never"}}
	help(mine, t.Context(), "quill", mine.Job.Folder)
	helper := <-came
	r.server.Send(ofNora(2))
	for who, host := range map[string]agents.Host{"a helper": helper.host, "someone else’s": r.runner.Agent(t, 2).Host} {
		if text, err := host.(agents.Proposing).Settings(); err == nil || text != "" {
			t.Errorf("%s got %q", who, text)
		}
		if id, err := host.(agents.Proposing).Propose(deploy); err == nil || id != "" {
			t.Errorf("%s proposed %q", who, id)
		}
	}
	helper.end <- "done"
}

func TestSettingsOfAComputerWithoutSandbox(t *testing.T) {
	r := set(t, func(s *settings.Settings) { s.Sandbox, s.Permissions.Internet = protocol.SandboxOff, protocol.Listed })
	r.server.Connected(1)
	r.server.Send(start(1))
	text, err := r.runner.Agent(t, 1).Host.(agents.Proposing).Settings()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(text, "There is none on this system") {
		return
	}
	has(t, text, "sandbox: off", "internet: listed. Agent's internet, such as for packages and GitHub. Nothing else now: it doesn't count while the sandbox is off")
	if strings.Contains(text, "others-") || strings.Contains(text, "chat-logins") {
		t.Error(text)
	}
}

// proposes has the agent ask for one change, and waits until the question is on the desktop.
func (r *trial) proposes(a *fake.Agent, setting, value string) (id string, q ask.Question) {
	r.t.Helper()
	id, err := a.Host.(agents.Proposing).Propose([]settings.Wanted{{Setting: setting, Value: value}})
	if err != nil {
		r.t.Fatal(err)
	}
	fake.Eventually(r.t, "the question", func() bool { return r.person.Open() == 1 })
	all := r.person.Asked()
	return id, all[len(all)-1]
}

func (r *trial) hears(a *fake.Agent, id string) string {
	r.t.Helper()
	ctx, stop := context.WithTimeout(r.t.Context(), 10*time.Second)
	defer stop()
	said, _, err := a.Host.(agents.Proposing).Wait(ctx, id)
	if err != nil {
		r.t.Fatal(err)
	}
	return said
}

func (r *trial) saved() settings.Settings {
	r.t.Helper()
	s, err := r.store.Load()
	if err != nil {
		r.t.Fatal(err)
	}
	return s
}

func TestAProposalIsOnlyDoneWithAPress(t *testing.T) {
	r := set(t, func(s *settings.Settings) { s.Permissions.PushMain = protocol.Ask })
	r.server.Connected(1)
	r.server.Send(start(1))
	a := r.runner.Agent(t, 1)
	host := a.Host.(agents.Proposing)
	id, q := r.proposes(a, "push-main", "allow")
	want := ask.Question{Listed: true, ID: id, Exact: true, Title: "Change settings of Outpost?", Yes: "Change", No: "Don’t change",
		Text: "Your agent in “" + start(1).Name + "” asks for it. Agents can do more after this. It counts for all your agents on this computer. Press Change only if you asked for it.\n> Push to main or master, and merge: Ask → Allow"}
	if q != want {
		t.Errorf("%+v\nand not\n%+v", q, want)
	}
	if p := r.Look().Agents[0].Proposes; p == nil || p.ID != id || p.Exact() != "Push to main or master, and merge: Ask → Allow" {
		t.Errorf("%+v", p)
	}
	if r.saved().Permissions.PushMain != protocol.Ask {
		t.Fatal("it was changed before anybody said yes")
	}
	if _, err := host.Propose([]settings.Wanted{{Setting: "deploy", Value: "never"}}); err == nil || !strings.Contains(err.Error(), id) {
		t.Errorf("a second one: %v", err)
	}
	// An answer for something else never comes to it, nor one that CloudReady sends
	r.server.Send(protocol.Answer{Request: id, Allow: true})
	if r.Answer(id, true) || r.Decide(id, true) {
		t.Error("another answer counted")
	}
	if found, _ := r.AnswerProposal("proposal_other", true, "in the test"); found {
		t.Error("another id counted")
	}
	ctx, stop := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer stop()
	if said, unseen, err := host.Wait(ctx, id); said != "" || unseen || err != nil {
		t.Error(said, unseen, err)
	}

	r.person.Answers <- ask.Yes
	said := r.hears(a, id)
	has(t, said, "The person changed it: Push to main or master, and merge: Ask → Allow. ", "You keep the earlier settings")
	if r.saved().Permissions.PushMain != protocol.Allow || r.Look().Agents[0].Proposes != nil || r.person.Open() != 0 {
		t.Errorf("%+v", r.Look().Agents[0])
	}
	if found, err := r.AnswerProposal(id, false, "in the test"); found || err != nil {
		t.Error("it counted twice")
	}
	if _, _, err := host.Wait(t.Context(), id); err == nil || host.Proposed() != "" {
		t.Error("it was said twice")
	}
	if !strings.Contains(r.log(), "--push-main allow, proposed by an agent and allowed on the desktop") {
		t.Error(r.log())
	}
	if _, err := host.Propose([]settings.Wanted{{Setting: "push-main", Value: "allow"}}); err == nil || err.Error() != "Nothing to change: push-main is allow already" {
		t.Error(err)
	}
}

func TestANoToAProposal(t *testing.T) {
	r := set(t, nil)
	r.server.Connected(1)
	r.server.Send(start(1))
	a := r.runner.Agent(t, 1)
	host := a.Host.(agents.Proposing)
	before := r.saved()
	id, _ := r.proposes(a, "agent-limit", "9")
	r.person.Answers <- ask.No
	// Nobody waits, so it comes with the next message, once
	said := ""
	fake.Eventually(t, "what came of it", func() bool { said = host.Proposed(); return said != "" })
	has(t, said, "The person said no")
	if host.Proposed() != "" {
		t.Error("it was said twice")
	}
	if _, _, err := host.Wait(t.Context(), id); err == nil {
		t.Error("it still waits")
	}
	if now := r.saved(); now.AgentLimit != before.AgentLimit {
		t.Error(now.AgentLimit)
	}
	if _, err := host.Propose([]settings.Wanted{{Setting: "deploy", Value: "never"}}); err == nil || !strings.Contains(err.Error(), "said no a short time ago") {
		t.Error(err)
	}
}

func TestAProposalGoesWithWhatItWasAbout(t *testing.T) {
	r := set(t, nil)
	r.server.Connected(1)
	r.server.Send(start(1))
	a := r.runner.Agent(t, 1)
	id, _ := r.proposes(a, "deploy", "allow")
	r.change(func(s *settings.Settings) { s.Permissions.Edit = protocol.Ask })
	r.Reload()
	if r.Look().Agents[0].Proposes == nil {
		t.Fatal("it went with another setting")
	}
	r.change(func(s *settings.Settings) { s.Permissions.Deploy = protocol.Never })
	r.Reload()
	has(t, r.hears(a, id), "changed while the person was asked")
	fake.Eventually(t, "the question is gone", func() bool { return r.person.Open() == 0 })

	// Changed in the file, and nobody told Outpost yet: what was shown isn't so any more
	id, _ = r.proposes(a, "deploy", "ask")
	r.change(func(s *settings.Settings) { s.Permissions.Deploy = protocol.Allow })
	if found, err := r.AnswerProposal(id, true, "in the test"); !found || err == nil {
		t.Error(found, err)
	}
	has(t, r.hears(a, id), "changed while the person was asked")
	if now := r.saved().Permissions.Deploy; now != protocol.Allow {
		t.Error(now)
	}

	r.Reload()
	id, _ = r.proposes(a, "deploy", "never")
	r.StopAgent(start(1).Start)
	fake.Eventually(t, "the question is gone", func() bool { return r.person.Open() == 0 })
	if found, _ := r.AnswerProposal(id, true, "in the test"); found || r.saved().Permissions.Deploy != protocol.Allow {
		t.Error("it counted after its agent was gone")
	}
}

func TestAProposalRejectsStaleSharing(t *testing.T) {
	r := set(t, nil)
	r.server.Connected(1)
	r.server.Send(start(1))
	a := r.runner.Agent(t, 1)
	id, _ := r.proposes(a, "edit", "never")
	r.change(sharing)
	if found, err := r.AnswerProposal(id, true, "in the test"); !found || err == nil {
		t.Error(found, err)
	}
	has(t, r.hears(a, id), "changed while the person was asked")
	if now := r.saved().Permissions.Edit; now != protocol.Allow {
		t.Error(now)
	}
}

func TestTwoPressesAtOnce(t *testing.T) {
	r := set(t, nil)
	r.server.Connected(1)
	r.server.Send(start(1))
	a := r.runner.Agent(t, 1)
	id, _ := r.proposes(a, "deploy", "allow")
	counted := make(chan bool, 20)
	for i := range 20 {
		go func() {
			found, _ := r.AnswerProposal(id, i%2 == 0, "in the test")
			counted <- found
		}()
	}
	n := 0
	for range 20 {
		if <-counted {
			n++
		}
	}
	if n != 1 {
		t.Errorf("%d counted", n)
	}
	if said, now := r.hears(a, id), r.saved().Permissions.Deploy; strings.Contains(said, "changed it") != (now == protocol.Allow) {
		t.Error(said, now)
	}
}

func TestWhatCanBeProposed(t *testing.T) {
	r := set(t, func(s *settings.Settings) {
		sharing(s)
		s.Sandbox, s.Permissions.Internet, s.Websites = protocol.SandboxOn, protocol.Listed, []string{"example.com"}
		s.OthersDeploy = protocol.AskThem
	})
	r.server.Connected(1)
	r.server.Send(start(1))
	a := r.runner.Agent(t, 1)
	host := a.Host.(agents.Proposing)
	if r.Look().Sandbox == protocol.SandboxOn {
		for _, c := range []struct{ setting, value, lines, means string }{
			{"websites-add", "https://registry.npmjs.org/x", "Websites that agents may reach: add registry.npmjs.org", "send to it what they can open. It counts for all agents on this computer, also those of others. "},
			{"websites-remove", "example.com", "Websites that agents may reach: take off example.com", "It counts for all agents on this computer, also those of others. "},
			{"internet", "allow", "Agent’s internet: Only these websites → Allow", "Agents can do more after this. It counts for all agents on this computer, also those of others. "},
			{"deploy", "allow", "Deploy or publish: Ask → Allow", "Agents can do more after this. It counts for all your agents on this computer. "}, // the others are asked about as before
			{"edit", "ask", "Read and edit files in the folder: Allow → Ask", "It counts for all agents on this computer, also those of others. "},
			{"browser-internet", "never", "Browser, public internet: Ask → Never", "It counts for all your agents on this computer. "},
			{"agent-limit", "12", "Agents at a time: 6 → 12", "More agents take more memory. "},
			{"agent-limit", "2", "Agents at a time: 6 → 2", ""},
		} {
			id, err := host.Propose([]settings.Wanted{{Setting: c.setting, Value: c.value}})
			if err != nil {
				t.Errorf("%s %s: %v", c.setting, c.value, err)
				continue
			}
			p := r.Look().Agents[0].Proposes
			if p.Exact() != c.lines || !strings.HasSuffix(p.Means, c.means) || c.means == "" && p.Means != "" {
				t.Errorf("%s %s: %q %q", c.setting, c.value, p.Exact(), p.Means)
			}
			r.change(func(s *settings.Settings) { // it goes, without a no
				if c.setting == "agent-limit" {
					s.AgentLimit = 7
				} else {
					s.Permissions.Internet, s.Permissions.Deploy, s.Permissions.Edit, s.BrowserInternet = protocol.Never, protocol.Never, protocol.Never, protocol.Never
				}
			})
			r.Reload()
			has(t, r.hears(a, id), "changed while")
			r.change(func(s *settings.Settings) {
				s.AgentLimit, s.Permissions.Internet, s.Permissions.Deploy, s.Permissions.Edit, s.BrowserInternet = 6, protocol.Listed, protocol.Ask, protocol.Allow, protocol.Ask
			})
			r.Reload()
		}
	}
	for _, c := range []struct{ setting, value, why string }{
		{"sandbox", "off", "Only the person turns the sandbox on or off"}, {"others-deploy", "person", "Only the person decides"}, {"default-agent", "codex", "there is no setting"},
		{"deploy", "maybe", "deploy can be allow, ask, never"}, {"websites-add", "10.0.0.1", ""}, {"agent-limit", "99", "from 1 to"}, {"server", "https://evil.example", "there is no setting"},
		{"graphics", "allow", "Nobody was asked"}, {"updates", "off", "can't update itself"}, {"agent-browser", "allow", "no browser"},
	} {
		if id, err := host.Propose([]settings.Wanted{{Setting: c.setting, Value: c.value}}); err == nil || id != "" || !strings.Contains(err.Error(), c.why) || strings.HasPrefix(err.Error(), "--") {
			t.Errorf("%s %s: %q %v", c.setting, c.value, id, err)
		}
	}
	if _, err := host.Propose([]settings.Wanted{{Setting: "deploy", Value: "allow"}, {Setting: "edit", Value: "ask"}}); err == nil {
		t.Error("two settings in one question")
	}
}

func TestPreferredBrowserDebuggerOnlyCountsForOwnAgents(t *testing.T) {
	r := &trial{lacks: func(protocol.Permission) string { return "" }}
	r.set(t, func(s *settings.Settings) {
		sharing(s)
		s.Sandbox = protocol.SandboxOn
		s.Browser = settings.Browser{Use: protocol.Allow, Preferred: settings.Headless}
	})
	r.server.Connected(1)
	r.server.Send(start(1))
	a := r.runner.Agent(t, 1)
	r.proposes(a, "preferred-browser", "debugger")
	p := r.Look().Agents[0].Proposes
	if strings.Contains(p.Means, "also those of others") || !strings.Contains(p.Means, "It counts for all your agents on this computer.") {
		t.Errorf("unexpected means: %q", p.Means)
	}
	if !strings.Contains(p.Means, "where you sign in") {
		t.Errorf("missing debugger warning: %q", p.Means)
	}
}

// nobody is a computer where no question can be shown.
type nobody struct{}

func (nobody) Ask(context.Context, ask.Question) (ask.Answer, error) {
	return ask.None, errors.New("no screen")
}

func TestAProposalThatNothingCanShow(t *testing.T) {
	r := &trial{desktop: nobody{}}
	r.set(t, nil)
	r.server.Connected(1)
	r.server.Send(start(1))
	a := r.runner.Agent(t, 1)
	host := a.Host.(agents.Proposing)
	id, err := host.Propose([]settings.Wanted{{Setting: "deploy", Value: "never"}})
	if err != nil {
		t.Fatal(err)
	}
	if said, unseen, err := host.Wait(t.Context(), id); said != "" || !unseen || err != nil {
		t.Error(said, unseen, err)
	}
	ctx, stop := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer stop()
	if said, unseen, err := host.Wait(ctx, id); said != "" || unseen || err != nil { // once, or an agent would ask again and again
		t.Error(said, unseen, err)
	}
	if found, err := r.AnswerProposal(id, true, "in a terminal"); !found || err != nil {
		t.Error(found, err)
	}
	has(t, r.hears(a, id), "The person changed it: Deploy or publish: Ask → Never")
}

func TestAProposalStaysWhenItsAgentIsRestarted(t *testing.T) {
	r := set(t, nil)
	r.server.Connected(1)
	r.server.GiveKeys()
	r.server.Send(start(1))
	a := r.runner.Agent(t, 1)
	a.Host.Running("session_1")
	id, _ := r.proposes(a, "deploy", "never")
	r.change(func(s *settings.Settings) { s.Permissions.Edit = protocol.Ask })
	r.Reload()
	if n, err := r.Restart("in the test"); n != 1 || err != nil {
		t.Fatal(n, err)
	}
	again := r.runner.Agent(t, 2)
	again.Host.Running("session_1")
	if p := r.Look().Agents[0].Proposes; p == nil || p.ID != id {
		t.Fatalf("%+v", p)
	}
	r.person.Answers <- ask.Yes
	said := ""
	fake.Eventually(t, "what came of it", func() bool { said = again.Host.(agents.Proposing).Proposed(); return said != "" })
	has(t, said, "The person changed it: Deploy or publish: Ask → Never")
}
