package control_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/ask"
	"github.com/oknormal/cloudready-outpost/internal/control"
	"github.com/oknormal/cloudready-outpost/internal/fake"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

// leads makes the program one with that name, as an update does: with a link, or on Windows, where one needs rights, with another file.
func leads(t *testing.T, name, to string) {
	t.Helper()
	os.Remove(name)
	err := error(nil)
	if runtime.GOOS != "windows" {
		err = os.Symlink(to, name)
	} else if data, e := os.ReadFile(to); e != nil {
		err = e
	} else {
		err = os.WriteFile(name, data, 0o700)
	}
	if err != nil {
		t.Fatal(err)
	}
}

// tested is a computer where tests say what `says` gives, and with the program of Quill.
func tested(t *testing.T, change func(*settings.Settings), says func(agents.Job, func(string)) (agents.Found, error)) (*trial, settings.Kind, *atomic.Int32) {
	t.Helper()
	fake.Holds(t)
	tests := &atomic.Int32{}
	r := &trial{tests: func(_ context.Context, job agents.Job, doing func(string)) (agents.Found, error) {
		tests.Add(1)
		return says(job, doing)
	}}
	r.set(t, change)
	program := filepath.Join(t.TempDir(), "quill-1.0")
	if err := os.WriteFile(program, []byte("1"), 0o700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(filepath.Dir(program), "quill")
	leads(t, link, program)
	k, err := r.store.NewKind("Quill", settings.WayACP, []string{link, "acp"}, "", "/")
	if err != nil {
		t.Fatal(err)
	}
	k.On = false
	r.server.Connected(1)
	return r, k, tests
}

func can(asks protocol.Could) agents.Found {
	return agents.Found{Version: "1.0", Can: protocol.Can{Tools: protocol.Does, Asks: asks, Resume: protocol.Does, Steer: protocol.Doesnt, Limit: protocol.Untried}}
}

func (r *trial) step(want control.Step) control.Trial {
	r.t.Helper()
	fake.Eventually(r.t, "the test is at "+string(want), func() bool { t := r.Look().Trial; return t != nil && t.Step == want })
	return *r.Look().Trial
}

func (r *trial) must(err error) {
	r.t.Helper()
	if err != nil {
		r.t.Fatal(err)
	}
}

func TestAnAgentIsAddedAfterATest(t *testing.T) {
	goes := make(chan bool)
	r, quill, tests := tested(t, allows, func(job agents.Job, doing func(string)) (agents.Found, error) {
		if job.Kind.ID != "quill" || job.Settings.Permissions.Edit != protocol.Allow || job.Sandbox != protocol.SandboxOn {
			t.Errorf("%+v", job)
		}
		doing("Now it looks at something.")
		<-goes
		return can(protocol.Doesnt), nil
	})
	r.must(r.Try(quill, false, "in the test"))
	fake.Eventually(t, "it says what it does", func() bool { return r.Look().Trial.Doing != "" })
	if err := r.Try(quill, false, "in the test"); err == nil {
		t.Error("two tests at once")
	}
	if err := r.KeepTrial(r.Look().Trial.ID); err == nil {
		t.Error("kept before it is over")
	}
	goes <- true
	is := r.step(control.Works)
	if !is.New || !is.Off || is.Cant != "" || is.Kind.Can.Tools != protocol.Does {
		t.Errorf("%+v", is)
	}
	if n := len(r.Look().Have); n != 1 {
		t.Errorf("it is there before the person wants it: %d", n)
	}
	r.must(r.KeepTrial(is.ID))
	r.knowsKinds("claude-code ready first, quill ready")
	if now := r.Look(); now.Trial != nil || len(now.Have) != 2 || now.Have[1].Tested == nil || now.Have[1].Version != "1.0" {
		t.Errorf("%+v", now)
	}
	// It was tested, so a chat only starts it. The next version is tested first, wherever an update puts it
	r.server.Send(startOf(1, "quill"))
	r.states("start_1", "starting running")
	if tests.Load() != 1 {
		t.Error("tested again")
	}
	os.WriteFile(filepath.Join(filepath.Dir(quill.Command[0]), "quill-2.0"), []byte("22"), 0o700)
	leads(t, quill.Command[0], filepath.Join(filepath.Dir(quill.Command[0]), "quill-2.0"))
	r.server.Send(startOf(2, "quill"))
	fake.Eventually(t, "it is tested", func() bool { return tests.Load() == 2 })
	r.states("start_2", "starting")
	goes <- true
	r.states("start_2", "starting running")
	if len(r.person.Asked()) != 0 {
		t.Error(r.person.Asked())
	}
	if runtime.GOOS == "windows" { // where this needs a link
		return
	}
	// Another one in its place is asked about
	other := filepath.Join(filepath.Dir(quill.Command[0]), "something")
	os.WriteFile(other, []byte("333"), 0o700)
	leads(t, quill.Command[0], other)
	r.person.Answers <- ask.No
	r.server.Send(startOf(3, "quill"))
	r.states("start_3", "starting failed:other")
	if q := r.person.Asked()[0]; !q.Exact || !strings.HasPrefix(q.Text, other+"\n\n") {
		t.Errorf("%+v", q)
	}
	r.person.Answers <- ask.Yes
	r.server.Send(startOf(4, "quill"))
	goes <- true
	r.states("start_4", "starting running")
}

func TestWhatATestFindsCountsForTheStart(t *testing.T) {
	asks := atomic.Pointer[protocol.Could]{}
	yes, no := protocol.Does, protocol.Doesnt
	asks.Store(&no)
	r, quill, tests := tested(t, func(s *settings.Settings) { allows(s); s.Permissions.Edit = protocol.Ask }, func(agents.Job, func(string)) (agents.Found, error) { return can(*asks.Load()), nil })
	quill.On = true
	r.store.ChangeKinds(func(all []settings.Kind) ([]settings.Kind, error) { return append(all, quill), nil })
	r.server.Send(startOf(1, "quill"))
	r.states("start_1", "starting failed:cant-keep")
	if r.server.Send(startOf(2, "quill")); true {
		r.states("start_2", "failed:cant-keep")
	}
	if tests.Load() != 1 {
		t.Error(tests.Load())
	}
	asks.Store(&yes)
	r.must(r.TryAgain("quill", false, "in the test"))
	r.step(control.Works)
	fake.Eventually(t, "it is saved", func() bool { return r.Look().Have[1].Can.Asks == yes })
	r.server.Send(startOf(3, "quill"))
	r.states("start_3", "starting running")
	// Two at once wait for the same test
	r.change(func(s *settings.Settings) { s.Sandbox = protocol.SandboxOff })
	r.server.Send(startOf(4, "quill"))
	r.server.Send(startOf(5, "quill"))
	r.states("start_4", "starting running")
	r.states("start_5", "starting running")
	if tests.Load() != 3 {
		t.Error(tests.Load())
	}
}

// It was added as one that speaks ACP, and the test found that it only prints its answer.
func TestAnAgentThatTurnsOutToOnlyReply(t *testing.T) {
	no := protocol.Doesnt
	r, quill, _ := tested(t, func(s *settings.Settings) { allows(s); s.Permissions.Edit = protocol.Ask }, func(agents.Job, func(string)) (agents.Found, error) {
		return agents.Found{Version: "1.0", Way: settings.WayReplies, Message: settings.OnInput, Can: protocol.Can{Tools: no, Asks: no, Resume: no, Steer: no, Limit: no}}, nil
	})
	r.must(r.Try(quill, false, "in the test"))
	is := r.step(control.Works)
	if is.Cant != protocol.AskedEdit {
		t.Errorf("%+v", is)
	}
	r.must(r.KeepTrial(is.ID))
	r.knowsKinds("claude-code ready first, quill ready")
	all, err := r.store.Kinds()
	r.must(err)
	if k := settings.KindOf(all, "quill"); k == nil || k.Way != settings.WayReplies || k.Takes() != settings.OnInput {
		t.Errorf("%+v", all)
	}
	r.server.Send(startOf(1, "quill"))
	r.states("start_1", "failed:cant-keep")
	r.change(func(s *settings.Settings) { s.Permissions.Edit = protocol.Never })
	r.server.Send(startOf(2, "quill"))
	r.states("start_2", "starting running")
}

func TestATestThatSaysWhyNot(t *testing.T) {
	says := atomic.Pointer[error]{}
	set := func(err error) { says.Store(&err) }
	r, quill, _ := tested(t, allows, func(agents.Job, func(string)) (agents.Found, error) { return agents.Found{}, *says.Load() })
	set(&agents.Unfit{Terminal: true, Said: "stdin is not a terminal"})
	r.must(r.Try(quill, true, "in the test"))
	if is := r.step(control.Unfit); !is.Terminal || is.Said != "stdin is not a terminal" {
		t.Errorf("%+v", is)
	}
	set(errors.New("the model is busy"))
	r.must(r.Try(quill, true, "in the test"))
	if is := r.step(control.Broken); is.Said != "the model is busy" {
		t.Errorf("%+v", is)
	}
	set(&agents.Failure{Reason: protocol.NotLoggedIn})
	r.must(r.Try(quill, true, "in the test"))
	if is := r.step(control.LoggedOut); is.HowToLogIn == "" {
		t.Errorf("%+v", is)
	}
	if len(r.Look().Have) != 1 {
		t.Error("it is there")
	}
	// The same before a chat
	quill.On = true
	r.store.ChangeKinds(func(all []settings.Kind) ([]settings.Kind, error) { return append(all, quill), nil })
	r.server.Send(startOf(1, "quill"))
	r.states("start_1", "starting failed:not-logged-in")
	r.knowsKinds("claude-code ready first, quill login")
	set(&agents.Unfit{Said: "?"})
	r.server.Send(startOf(2, "quill"))
	r.states("start_2", "starting failed:other")
	r.knowsKinds("claude-code ready first, quill failed")
	r.must(r.EndTrial(r.Look().Trial.ID))
	if r.Look().Trial != nil {
		t.Error("it stays")
	}
}

func TestWebsitesThatAnAgentNeeds(t *testing.T) {
	r, quill, tests := tested(t, allows, func(job agents.Job, _ func(string)) (agents.Found, error) {
		if !slices.Contains(job.Kind.Websites, "api.quill.example") {
			return agents.Found{Refused: []string{"stats.quill.example", "api.quill.example"}}, errors.New("no connection")
		}
		found := can(protocol.Does)
		found.Refused = []string{"stats.quill.example"}
		return found, nil
	})
	quill.Command = append(quill.Command, "--name", "two words")
	r.must(r.Try(quill, true, "in the test"))
	if line := "Testing Quill, in the test: " + settings.Line(quill.Command); !strings.Contains(r.log(), line) {
		t.Errorf("%q isn't in the log:\n%s", line, r.log())
	}
	is := r.step(control.Asking)
	if is.Website != "stats.quill.example" {
		t.Errorf("%+v", is)
	}
	r.must(r.AnswerTrial(is.ID, is.Website, false))
	fake.Eventually(t, "the next one", func() bool { return r.Look().Trial.Website == "api.quill.example" })
	if r.AnswerTrial(is.ID, is.Website, true) == nil || r.AnswerTrial(is.ID, "", true) == nil {
		t.Error("an answer about another website counted")
	}
	r.must(r.AnswerTrial(is.ID, "api.quill.example", true))
	r.step(control.Works)
	r.knowsKinds("claude-code ready first, quill ready")
	if have := r.Look().Have; tests.Load() != 2 || !slices.Equal(have[1].Websites, []string{"api.quill.example"}) {
		t.Errorf("%d %+v", tests.Load(), have)
	}
}

func TestAnUpdateWaitsForATest(t *testing.T) {
	r, quill, _ := tested(t, allows, func(job agents.Job, _ func(string)) (agents.Found, error) {
		if len(job.Kind.Websites) == 0 {
			return agents.Found{Refused: []string{"api.quill.example"}}, errors.New("no connection")
		}
		return can(protocol.Does), nil
	})
	if busy, _, _ := r.Busy(); busy {
		t.Error("nothing is going on yet")
	}
	r.must(r.Try(quill, true, "in the test"))
	is := r.step(control.Asking)
	if busy, working, agents := r.Busy(); !busy || working != 0 || agents != 0 {
		t.Error("an update can end the test:", busy, working, agents)
	}
	r.must(r.AnswerTrial(is.ID, is.Website, true))
	r.step(control.Works)
	fake.Eventually(t, "nothing that an update waits for", func() bool { busy, _, _ := r.Busy(); return !busy })
}

func TestFindingAgents(t *testing.T) {
	fake.Holds(t)
	there := atomic.Pointer[[]settings.Kind]{}
	there.Store(&[]settings.Kind{})
	goose := settings.Kind{ID: "goose", Name: "Goose", Way: settings.WayACP, Command: []string{"/x/goose", "acp"}, Can: settings.Untried()}
	r := &trial{find: func(has []settings.Kind) []settings.Kind {
		return slices.DeleteFunc(slices.Clone(*there.Load()), func(k settings.Kind) bool { return settings.KindOf(has, k.ID) != nil })
	}}
	r.set(t, allows)
	r.server.Connected(1)
	there.Store(&[]settings.Kind{goose})
	r.LookAgain()
	fake.Eventually(t, "it is found", func() bool { return len(r.Look().Found) == 1 })
	fake.Eventually(t, "the person hears of it", func() bool { return r.person.Open() == 1 })
	if q := r.person.Asked()[0]; q.Title != "Goose is on this computer" || q.Page != "agents" || !q.Listed {
		t.Errorf("%+v", q)
	}
	r.person.Answers <- ask.No
	r.knowsKinds("claude-code ready first")
	// Once, also after a restart
	r.quit()
	r.run()
	fake.Eventually(t, "it is found", func() bool { return len(r.Look().Found) == 1 })
	other := goose
	other.ID, other.Name = "gemini", "Gemini CLI"
	there.Store(&[]settings.Kind{goose, other})
	r.LookAgain()
	fake.Eventually(t, "the person hears of the other", func() bool { return len(r.person.Asked()) == 2 })
	if q := r.person.Asked()[1]; q.Title != "Gemini CLI is on this computer" {
		t.Errorf("%+v", q)
	}
	r.server.Send(startOf(1, "goose"))
	r.states("start_1", "failed:no-agent")
}

func TestATestThatWorksEndsALimit(t *testing.T) {
	limited := atomic.Bool{}
	r, quill, _ := tested(t, allows, func(agents.Job, func(string)) (agents.Found, error) {
		if limited.Load() {
			return agents.Found{}, &agents.Failure{Reason: protocol.Limit}
		}
		return can(protocol.Does), nil
	})
	limited.Store(true)
	quill.On = true
	r.store.ChangeKinds(func(all []settings.Kind) ([]settings.Kind, error) { return append(all, quill), nil })
	r.server.Send(startOf(1, "quill"))
	r.states("start_1", "starting failed:limit")
	r.knowsKinds("claude-code ready first, quill limit")
	limited.Store(false)
	r.must(r.Try(quill, false, "in the test"))
	r.knowsKinds("claude-code ready first, quill ready")
}

func TestTrialKeepsObservedChecksAndFinishesInterruptedOnes(t *testing.T) {
	release := make(chan struct{})
	r, kind, _ := tested(t, allows, func(job agents.Job, _ func(string)) (agents.Found, error) {
		job.Check("start", "Start the agent", "passed", "")
		job.Check("tools", "Use CloudReady tools", "failed", "Tool server refused the connection.")
		job.Check("edit", "File editing", "active", "")
		job.Check("resume", "Continue after a restart", "pending", "")
		<-release
		return can(protocol.Does), errors.New("agent exited during the edit check")
	})
	r.must(r.Try(kind, false, "test"))
	fake.Eventually(t, "check observations", func() bool { return len(r.Look().Trial.Checks) == 4 })
	snapshot := r.Look().Trial
	close(release)
	result := r.step(control.Broken)
	if snapshot.Checks[2].State != "active" {
		t.Fatal("an earlier snapshot changed", snapshot.Checks)
	}
	if result.Checks[0].State != "passed" || result.Checks[1].Detail != "Tool server refused the connection." || result.Checks[2].State != "failed" || result.Checks[2].Detail != result.Said || result.Checks[3].State != "unknown" {
		t.Fatalf("%+v", result)
	}
}

func TestRefreshAgentsCoalescesAndReconciles(t *testing.T) {
	fake.Holds(t)
	var scans atomic.Int32
	there := atomic.Pointer[[]settings.Kind]{}
	there.Store(&[]settings.Kind{})
	entered, release := make(chan struct{}, 1), make(chan struct{})
	r := &trial{find: func(has []settings.Kind) []settings.Kind {
		n := scans.Add(1)
		if n == 2 {
			entered <- struct{}{}
			<-release
		}
		return slices.Concat(slices.Clone(*there.Load()), has)
	}}
	r.set(t, allows)
	r.server.Connected(1)
	fake.Eventually(t, "startup scan completes", func() bool { return scans.Load() == 1 && !r.Look().Finding })
	before := r.Look().Have
	r.RefreshAgents()
	<-entered
	if !r.Look().Finding {
		t.Fatal("scan progress is missing")
	}
	for range 10 {
		r.RefreshAgents()
	}
	close(release)
	fake.Eventually(t, "unchanged scan completes", func() bool { return !r.Look().Finding && r.Look().FoundStatus == "Refresh complete. No changes." })
	if scans.Load() != 2 {
		t.Fatal("busy refresh queued duplicate scans", scans.Load())
	}
	agy := settings.Kind{ID: "antigravity", Name: "Antigravity CLI", Way: settings.WayACP, Command: []string{"agy", "acp"}, Can: settings.Untried()}
	there.Store(&[]settings.Kind{agy})
	r.RefreshAgents()
	fake.Eventually(t, "new installation found", func() bool { return len(r.Look().Found) == 1 && !r.Look().Finding })
	if !slices.EqualFunc(before, r.Look().Have, func(a, b settings.Kind) bool { return a.ID == b.ID && a.On == b.On && a.First == b.First }) || r.Look().Trial != nil {
		t.Fatal("discovery changed selections or started a trial")
	}
	there.Store(&[]settings.Kind{})
	r.RefreshAgents()
	fake.Eventually(t, "removed installation reconciled", func() bool { return len(r.Look().Found) == 0 && !r.Look().Finding })
}
