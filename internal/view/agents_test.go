package view

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/control"
	"github.com/oknormal/cloudready-outpost/internal/fake"
	"github.com/oknormal/cloudready-outpost/internal/journal"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
	"github.com/oknormal/cloudready-outpost/internal/window"
)

func init() { fake.Everywhere() }

func acp(id, name string, change func(*settings.Kind)) settings.Kind {
	k := settings.Kind{ID: id, Name: name, Way: settings.WayACP, Command: []string{"/usr/bin/" + id, "--acp"}, On: true, Tested: &settings.Tested{},
		Can: protocol.Can{Tools: protocol.Does, Asks: protocol.Does, Resume: protocol.Doesnt, Steer: protocol.Doesnt, Limit: protocol.Untried}}
	if change != nil {
		change(&k)
	}
	return k
}

func TestHowAgentsAreShown(t *testing.T) {
	fake.Holds(t)
	s := state()
	s.Have = []settings.Kind{
		{ID: protocol.ClaudeCode, Name: "Claude Code", Way: settings.WayOwn, On: true, First: true, Others: true},
		acp("quill", "Quill", nil), acp("reed", "Reed", func(k *settings.Kind) { k.Can.Tools = protocol.Doesnt }), acp("new", "New", func(k *settings.Kind) { k.Tested = nil }),
		acp("rash", "Rash", func(k *settings.Kind) { k.Can.Asks = protocol.Doesnt }), acp("full", "Full", nil), acp("out", "Out", nil), acp("gone", "Gone", nil),
		acp("off", "Off", func(k *settings.Kind) { k.On = false }),
	}
	s.Found = []settings.Kind{acp("gemini", "Gemini CLI", nil), acp("devin", "Devin", nil)}
	s.Settings.Permissions.Edit = protocol.Ask
	for _, k := range s.Have {
		if k.On {
			s.Kinds = append(s.Kinds, k.Told(protocol.Ready))
		}
	}
	today := time.Now().Truncate(24 * time.Hour).Add(time.Minute)
	s.Kinds[5].State, s.Kinds[5].Resets = protocol.AtLimit, today.AddDate(0, 0, 3).UTC().Format(time.RFC3339)
	s.Kinds[6].State, s.Kinds[7].State = protocol.NeedsLogin, protocol.CantStart
	said := func(w window.Agents) string {
		var lines []string
		for _, k := range slices.Concat(w.On, w.Off) {
			line := k.Name + ": " + k.Doing.Text
			if k.First {
				line += " checked"
			}
			if k.Icon != "" {
				line += " logo " + k.Icon
			}
			if k.Added {
				line += " added"
			}
			if k.Needs {
				line += " needs its folder"
			}
			lines = append(lines, line)
		}
		return strings.Join(lines, "\n")
	}
	w := Of(s).Window().Settings.Agents
	want := `Claude Code: Ready, default agent checked logo claude-code
Quill: Ready added
Reed: Limited, only replies added
New: Ready, tested before its first chat added
Rash: Can’t start with your permissions added
Full: At its usage limit until ` + today.AddDate(0, 0, 3).Local().Format("Mon, Jan 2, 3:04 PM") + ` added
Out: Not logged in added
Gone: Can’t start added
Off:  added
Gemini CLI:  logo gemini
Devin:  logo devin needs its folder`
	if got := said(w); got != want {
		t.Errorf("%s\n\nnot\n\n%s", got, want)
	}
	if note := w.On[4].Note; note != "It doesn’t ask before edits and commands. “Read and edit files in the folder” is set to Ask." {
		t.Error(note)
	}
	if !w.Adds || !w.Login || !w.Changes {
		t.Errorf("%+v", w)
	}
	s.Sandbox = protocol.SandboxOff
	w = Of(s).Window().Settings.Agents
	if got := said(w); !strings.Contains(got, "Quill: Ready added") || strings.Contains(got, "needs its folder") || w.Login {
		t.Error(got)
	}
}

func TestATestInWords(t *testing.T) {
	s := state()
	is := control.Trial{ID: "trial_1", Kind: acp("quill", "Quill", nil), New: true, Off: true}
	for _, one := range []struct {
		change func(*control.Trial)
		want   string
	}{
		{func(t *control.Trial) { t.Step, t.Doing = control.Testing, "It starts Quill." }, "Testing Quill … | end"},
		{func(t *control.Trial) { t.Step, t.Website = control.Asking, "api.quill.example" }, "Quill needs api.quill.example. Allow it for Quill? | no yes"},
		{func(t *control.Trial) { t.Step = control.Works }, "Quill works. Turn it on? | end keep"},
		{func(t *control.Trial) { t.Step, t.New, t.Off = control.Works, false, false }, "Quill works | end"},
		{func(t *control.Trial) { t.Step, t.Kind.Can.Tools = control.Works, protocol.Doesnt }, "Quill is limited to chat replies. Turn it on? | end keep"},
		{func(t *control.Trial) { t.Step, t.Cant = control.Works, protocol.AskedDeploy }, "Quill works. Turn it on? With your permissions it can’t start. It doesn’t ask before edits and commands. “Deploy or publish” is set to Ask. | end keep"},
		{func(t *control.Trial) { t.Step, t.HowToLogIn = control.LoggedOut, "Run `quill login` in a terminal" }, "Quill isn’t logged in | end change again"},
		{func(t *control.Trial) { t.Step, t.New = control.LoggedOut, false }, "Quill isn’t logged in | end again"},
		{func(t *control.Trial) { t.Step, t.Terminal = control.Unfit, true }, "Quill can’t be used with this command It wants a terminal, and Outpost has none for it. | end change"},
		{func(t *control.Trial) { t.Step = control.Unfit }, "Quill can’t be used with this command It doesn’t speak ACP with this command. | end change"},
		{func(t *control.Trial) { t.Step, t.Replies = control.Unfit, true }, "Quill can’t be used with this command It doesn’t speak ACP with this command, and doesn’t print an answer to a message. | end change"},
		{func(t *control.Trial) {
			t.Step, t.Replies, t.Kind.Way = control.Unfit, true, settings.WayReplies
		}, "Quill can’t be used with this command It gets a message with this command, and doesn’t print the answer. | end change"},
		{func(t *control.Trial) { t.Step, t.New = control.Broken, false }, "Quill couldn’t be tested | end again"},
	} {
		now := is
		one.change(&now)
		q := TestOf(now, s)
		said := strings.TrimSpace(q.Title+" "+q.Wrong) + " |"
		for _, a := range q.Answers {
			said += " " + a.Value
		}
		if said != one.want {
			t.Errorf("%s\nnot\n%s", said, one.want)
		}
	}
}

// What the person does on the page, from the form to an agent that is on the list.
func TestAddingAnAgentInTheWindow(t *testing.T) {
	for _, command := range []string{"~/quill", "quill"} {
		t.Run(command, func(t *testing.T) { testAddingAnAgentInTheWindow(t, command) })
	}
}

func testAddingAnAgentInTheWindow(t *testing.T, command string) {
	fake.Holds(t)
	home, _ := filepath.EvalSymlinks(t.TempDir())
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	quill := filepath.Join(home, "quill")
	if runtime.GOOS == "windows" {
		quill += ".exe"
		if command != "quill" {
			command += ".exe"
		}
	}
	t.Setenv("PATH", home+string(os.PathListSeparator)+os.Getenv("PATH"))
	shown := settings.Line([]string{quill})
	if command == "quill" {
		shown = command
	}
	os.WriteFile(quill, []byte("1"), 0o700)
	os.WriteFile(filepath.Join(home, "script"), []byte("#!/usr/bin/env bash\n"), 0o700)
	os.Mkdir(filepath.Join(home, ".quill"), 0o700)
	store := settings.Store{Folder: filepath.Join(home, "settings")}
	if _, err := store.Change(func(s *settings.Settings) error { return nil }); err != nil {
		t.Fatal(err)
	}
	// This scenario starts with Claude explicitly enabled.
	if _, err := store.ChangeKinds(func(all []settings.Kind) ([]settings.Kind, error) {
		_, err := settings.ChangeKind(&all, protocol.ClaudeCode, settings.TurnOn)
		return all, err
	}); err != nil {
		t.Fatal(err)
	}
	answer := make(chan error)
	runner := &fake.Tester{Runner: &fake.Runner{}, Tests: func(_ context.Context, job agents.Job, _ func(string)) (agents.Found, error) {
		err := <-answer
		if err == nil {
			job.Check("start", "Start the agent", "passed", "")
		}
		return agents.Found{Version: "1.0", Can: acp("", "", nil).Can}, err
	}}
	c, err := control.New(control.Config{Version: "0.4.0", Computer: "desk", System: protocol.Linux, Store: store, Journal: journal.Open(store.Log()), Runner: runner, Desktop: fake.NewPerson(), Times: fake.Quick})
	if err != nil {
		t.Fatal(err)
	}
	ctx, quit := context.WithCancel(t.Context())
	over := make(chan struct{})
	go func() { defer close(over); c.Run(ctx) }()
	defer func() { quit(); <-over }()
	h := Hands{Control: c, Where: "in the test"}
	press := func(a window.Action) error {
		v := Of(c.Look())
		if err := v.Window().Allows(a); err != nil {
			return err
		}
		return h.Do(v.Pressed(a))
	}
	must := func(a window.Action) {
		t.Helper()
		if err := press(a); err != nil {
			t.Fatalf("%+v: %v", a, err)
		}
	}
	page := func() window.Agents { return Of(c.Look()).Window().Settings.Agents }
	comes := func(title string) window.Question {
		t.Helper()
		fake.Eventually(t, title, func() bool { q := page().Test; return q != nil && q.Title == title })
		return *page().Test
	}
	types := func(command, name, login string) window.Action {
		return window.Action{Do: window.AddAgent, Typed: &window.Typed{Command: command, Name: name, Login: login}}
	}
	for _, bad := range []window.Action{types("quill | tee", "Quill", ""), types("~/nothing", "Quill", ""), types("~/quill", "Claude Code", ""), types("~/quill", "...", ""), types("~/quill", "Quill", "~"), types("~/script", "Quill", "~/.quill")} {
		if err := press(bad); err == nil {
			t.Errorf("%+v worked", bad.Typed)
		}
	}
	add := types(command+" serve --acp", "Quill", "~/.quill")
	must(add)
	testing := comes("Testing Quill …")
	if press(add) == nil {
		t.Error("two tests at once")
	}
	answer <- &agents.Unfit{Terminal: true, Said: "stdin is not a terminal"}
	q := comes("Quill can’t be used with this command")
	if form := page().Form; form.Command != shown+" serve --acp" || form.Name != "Quill" || form.Login != filepath.Join("~", ".quill") {
		t.Errorf("%+v", form)
	}
	if press(window.Action{Do: window.Answer, ID: testing.ID, Value: endIt}) == nil {
		t.Error("an answer to what isn't there any more counted")
	}
	must(window.Action{Do: window.Answer, ID: q.ID, Value: window.ChangeIt})
	if page().Test != nil {
		t.Error("the test is still there")
	}
	must(add)
	answer <- &agents.Failure{Reason: protocol.NotLoggedIn, Err: os.ErrNotExist}
	must(window.Action{Do: window.Answer, ID: comes("Quill isn’t logged in").ID, Value: again})
	answer <- nil
	q = comes("Quill works. Turn it on?")
	if len(q.Checks) != 1 || q.Checks[0].State != "passed" || q.Exact != shown+" serve --acp" {
		t.Errorf("%+v", q)
	}
	must(window.Action{Do: window.Answer, ID: q.ID, Value: keepIt})
	if on := page().On; len(on) != 2 || on[1].Doing.Text != "Ready" || page().Test != nil {
		t.Fatalf("%+v", on)
	}
	must(window.Action{Do: window.MakeDefault, ID: "quill"})
	if on := page().On; on[0].First || !on[1].First || press(window.Action{Do: window.MakeDefault, ID: "quill"}) == nil {
		t.Errorf("%+v", on)
	}
	must(window.Action{Do: window.TurnOff, ID: "quill"})
	must(window.Action{Do: window.TurnOff, ID: protocol.ClaudeCode})
	if w := page(); len(w.On) != 0 || len(w.Off) != 2 {
		t.Errorf("%+v", w)
	}
	must(window.Action{Do: window.TurnOn, ID: protocol.ClaudeCode}) // needs no test
	must(window.Action{Do: window.TurnOn, ID: "quill"})
	answer <- nil
	must(window.Action{Do: window.Answer, ID: comes("Quill works. Turn it on?").ID, Value: keepIt})
	must(window.Action{Do: window.TestAgent, ID: "quill"})
	answer <- nil
	must(window.Action{Do: window.Answer, ID: comes("Quill works").ID, Value: endIt})
	if press(window.Action{Do: window.RemoveAgent, ID: protocol.ClaudeCode}) == nil {
		t.Error("Claude Code was removed")
	}
	must(window.Action{Do: window.RemoveAgent, ID: "quill"})
	if _, err := os.Stat(filepath.Join(home, ".quill")); len(page().On) != 1 || err != nil {
		t.Errorf("%+v %v", page(), err)
	}
}

func TestTestChecksAndRuntimeCommand(t *testing.T) {
	kind := acp("codex", "Codex", nil)
	checks := []agents.TestCheck{{ID: "start", Label: "Start the agent", State: "passed"}, {ID: "tools", Label: "Use CloudReady tools", State: "active"}, {ID: "edit", Label: "File editing", State: "pending"}}
	for _, step := range []control.Step{control.Testing, control.Asking, control.LoggedOut} {
		q := TestOf(control.Trial{Kind: kind, Step: step, Checks: checks}, control.State{})
		if q.Exact != "" || len(q.Checks) != 3 || q.Checks[1].State != "active" {
			t.Fatalf("%s: %+v", step, q)
		}
		if step == control.Testing && (q.Answers[0].Label != "Stop the test" || len(q.Texts) != 1 || q.Texts[0] != "Testing in a temporary folder. Your project files stay untouched.") {
			t.Fatalf("%+v", q)
		}
	}
	checks[1].State, checks[1].Detail = "failed", "The agent could not connect to the tool server."
	q := TestOf(control.Trial{Kind: kind, Step: control.Works, Checks: checks}, control.State{})
	if len(q.Facts) != 0 || !strings.Contains(q.Checks[1].Detail, checks[1].Detail) || q.Checks[1].State != "failed" {
		t.Fatalf("%+v", q)
	}
}

func TestInterventionFixes(t *testing.T) {
	for _, state := range []string{"asked", "blocked"} {
		for id, fix := range map[string]string{"command": "allowlist", "edit": "project file edits", "tools": "MCP server"} {
			q := TestOf(control.Trial{Kind: acp("codex", "Codex", nil), Step: control.Works, Checks: []agents.TestCheck{{ID: id, State: state}}}, control.State{})
			if len(q.Checks) != 1 || q.Checks[0].State != state || !strings.Contains(q.Checks[0].Detail, fix) {
				t.Fatal(q.Checks)
			}
		}
	}
}

func TestFreshDesktopHasNoEnabledAgent(t *testing.T) {
	store := settings.Store{Folder: t.TempDir()}
	if _, err := store.Change(func(*settings.Settings) error { return nil }); err != nil {
		t.Fatal(err)
	}
	all, err := store.Kinds()
	if err != nil {
		t.Fatal(err)
	}
	s := state()
	s.Have = all
	s.Found = []settings.Kind{acp("codex", "Codex", nil)}
	page := agentsOf(s)
	if len(page.On) != 0 || !strings.Contains(page.Note, "No agent is enabled") {
		t.Fatalf("fresh desktop assumed an agent: %+v", page)
	}
	if !slices.ContainsFunc(page.Off, func(k window.Kind) bool { return k.ID == protocol.ClaudeCode }) {
		t.Fatal("Claude cannot be explicitly selected")
	}
}
