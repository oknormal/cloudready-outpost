package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/ask"
	"github.com/oknormal/cloudready-outpost/internal/fake"
	"github.com/oknormal/cloudready-outpost/internal/known"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

func init() { fake.Everywhere() }

func TestAddAnAgent(t *testing.T) {
	r := set(t)
	fail := error(nil)
	r.tests(func(ctx context.Context, job agents.Job, doing func(string)) (agents.Found, error) {
		doing("Whether it answers")
		time.Sleep(time.Second / 2) // so that a command sees it
		if fail != nil {
			return agents.Found{}, fail
		}
		return agents.Found{Version: "1.2", Can: protocol.Can{Tools: protocol.Does, Asks: protocol.Does, Resume: protocol.Doesnt, Steer: protocol.Doesnt, Limit: protocol.Untried}}, nil
	})
	r.person.Answers <- ask.Yes
	if _, err := r.install(); err != nil {
		t.Fatal(err)
	}
	home, _ := os.UserHomeDir()
	program := filepath.Join(home, "quill")
	if runtime.GOOS == "windows" {
		program += ".exe"
	}
	if err := os.WriteFile(program, []byte("#!/usr/bin/env node\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	os.MkdirAll(filepath.Join(home, ".quill"), 0o700)
	r.secret(".aws/credentials")
	has(t, r.must("agents"), "Claude Code: Off", "No agent is enabled", "agents add NAME", "Outpost machine", "headless method", "not login commands")

	add := []string{"agents", "add", "Quill", "--login", "~/.quill", "--", program, "serve", "--acp", "two words", "; rm -rf ~", "a\u202eb"}
	for _, answer := range []ask.Answer{ask.No, ask.None} {
		r.person.Answers <- answer
		if _, err := r.do(add...); err == nil {
			t.Errorf("added after %v", answer)
		}
	}
	desktop := r.Desktop
	r.Desktop = ask.Nobody{}
	if _, err := r.do(add...); err == nil {
		t.Error("added with nobody there")
	}
	r.Desktop = desktop
	if said := r.must("agents"); strings.Contains(said, "Quill") {
		t.Error(said)
	}

	if runtime.GOOS == "darwin" { // where the sandbox has no place for it
		return
	}
	fail = &agents.Unfit{Terminal: true, Said: "Welcome to Quill"}
	r.person.Answers <- ask.Yes
	said, err := r.do(add...)
	if err == nil {
		t.Error("one that can't be used was added")
	}
	has(t, said, "Whether it answers", "can’t be used with this command", "It wants a terminal", "Welcome to Quill")
	fail = &agents.Failure{Reason: protocol.NotLoggedIn, Err: errors.New("no login")}
	r.person.Answers <- ask.Yes
	if said, err = r.do(add...); err == nil {
		t.Error("one without a login was added")
	}
	has(t, said, "Quill isn’t logged in", "Outpost machine", "headless", "not a login command", "stop and report")
	if said := r.must("agents"); strings.Contains(said, "Quill") {
		t.Error(said)
	}

	fail = nil
	r.person.Answers <- ask.Yes
	has(t, r.must(add...), "Whether it answers", "Supports approval requests: Yes", "Quill is turned on")
	asked := r.person.Asked()
	q := asked[len(asked)-1]
	if !q.Exact || !strings.HasPrefix(q.Text, settings.Line([]string{program})+" serve --acp 'two words' '; rm -rf ~' ") || strings.Contains(q.Text, "\u202e") {
		t.Errorf("%+v", q)
	}
	if noSandbox() {
		has(t, q.Text, "The Outpost sandbox is unavailable", "can read or change files outside your project folder")
	} else {
		has(t, q.Text, filepath.Join("~", ".quill"), "no other login")
	}
	has(t, r.must("agents"), "Quill: ", "serve --acp 'two words'", filepath.Join("~", ".quill"))

	before := len(r.person.Asked())
	for _, bad := range [][]string{
		add, {"agents", "add", "quill", "--", program}, {"agents", "add", "Claude Code", "--", program}, {"agents", "add", "Other"}, {"agents", "add", "Other", "--"}, {"agents", "add", "--", program},
		{"agents", "add", "Other", "--login", "~/.aws", "--", program}, {"agents", "add", "Other", "--login", "~", "--", program}, {"agents", "add", "Other", "--", "there-is-no-such-program"},
		{"agents", "add", "Other", program}, {"agents", "add", "Other", "--", program, strings.Repeat("x", 100_000)}, {"agents", "remove", "Claude Code"}, {"agents", "remove", "nobody"}, {"agents", "off"}, {"agents", "nothing"},
	} {
		if _, err := r.do(bad...); err == nil {
			t.Errorf("%q worked", bad)
		}
	}
	if n := len(r.person.Asked()); n != before {
		t.Errorf("it asked %d times about what can't be", n-before)
	}

	has(t, r.must("agents", "test", "quill"), "Quill works", "Continues after a restart: No")
	for _, not := range []string{"nobody", "Claude Code"} {
		if _, err := r.do("agents", "test", not); err == nil {
			t.Errorf("%s was tested", not)
		}
	}

	has(t, r.must("agents", "off", "claude-code"), "Claude Code is off")
	has(t, r.must("agents"), "Claude Code: Off", "Quill: Ready, default agent")
	r.must("agents", "on", "Claude Code")
	has(t, r.must("agents", "first", "Claude Code"), "Claude Code is the default agent")
	has(t, r.must("agents", "first", "quill"), "Quill is the default agent")
	r.must("agents", "remove", "quill")
	all, err := r.Store.Kinds()
	if err != nil || len(all) != 1 || !settings.KindOf(all, "claude-code").First {
		t.Errorf("%+v %v", all, err)
	}
	if _, err := os.Stat(filepath.Join(home, ".quill")); err != nil {
		t.Error("its folder is gone")
	}
}

func TestAnAgentThatOthersCouldChange(t *testing.T) {
	r := set(t)
	r.person.Answers <- ask.Yes
	if _, err := r.install(); err != nil {
		t.Fatal(err)
	}
	now, _ := r.Store.Load()
	now.CommonFolder, now.Sandbox = filepath.Join(r.Folder, "dev"), "on"
	quill := filepath.Join(r.Folder, "dev", "quill", "bin", "quill.js")
	os.MkdirAll(filepath.Dir(quill), 0o700)
	os.WriteFile(quill, []byte("#!/usr/bin/env node\n"), 0o700)
	os.WriteFile(filepath.Join(r.Folder, "dev", "quill", "package.json"), []byte("{}"), 0o600)
	text, err := adding(settings.Kind{Name: "Quill", Command: []string{quill}}, now)
	if err != nil {
		t.Fatal(err)
	}
	has(t, text, "one of them could change it")
}

func TestDetectedAgentsIncludeAddGuidance(t *testing.T) {
	r := set(t)
	detected := []settings.Kind{
		{ID: "gemini", Name: "Gemini CLI", Way: settings.WayACP, Can: settings.Untried(), Command: []string{"gemini", "--acp"}},
		{ID: "quill", Name: "Quill", Way: settings.WayACP, Can: settings.Untried(), Command: []string{"quill", "acp"}},
	}
	r.Find = func(all []settings.Kind) []settings.Kind {
		var found []settings.Kind
		for _, k := range detected {
			if settings.KindOf(all, k.ID) == nil {
				found = append(found, k)
			}
		}
		return found
	}
	has(t, r.must("agents"), "Ask your agent to add Gemini CLI to Outpost.", "Ask your agent to add Quill to Outpost.")
	if _, err := r.Store.ChangeKinds(func(all []settings.Kind) ([]settings.Kind, error) {
		return append(all, detected[0]), nil
	}); err != nil {
		t.Fatal(err)
	}
	said := r.must("agents")
	has(t, said, "Ask your agent to add Quill to Outpost.")
	if strings.Contains(said, "Ask your agent to add Gemini CLI to Outpost.") {
		t.Fatal("already added agent still has add guidance:\n" + said)
	}
}

// One that was found is only started after a yes, and one that nobody can test yet is added all the same.
func TestTurnOnWhatWasFound(t *testing.T) {
	for _, byName := range []bool{false, true} {
		t.Run(map[bool]string{false: "explicit path", true: "PATH name"}[byName], func(t *testing.T) { testTurnOnWhatWasFound(t, byName) })
	}
}

func testTurnOnWhatWasFound(t *testing.T, byName bool) {
	fake.Holds(t)
	r := set(t)
	program := filepath.Join(r.Folder, "quill")
	if runtime.GOOS == "windows" {
		program += ".exe"
	}
	os.WriteFile(program, []byte("#!/usr/bin/env node\n"), 0o700)
	if byName {
		t.Setenv("PATH", r.Folder+string(os.PathListSeparator)+os.Getenv("PATH"))
		program = "quill"
	}
	quill := settings.Kind{ID: "quill", Name: "Quill", Way: settings.WayACP, Command: []string{program, "acp"}, Can: settings.Untried()}
	find := func(has []settings.Kind) []settings.Kind {
		if settings.KindOf(has, quill.ID) != nil {
			return nil
		}
		return []settings.Kind{quill}
	}
	r.Find, r.service.app.Find = find, find
	r.service.app.Desktop = fake.NewPerson() // whom it tells what it found
	tests := 0
	r.tests(func(context.Context, agents.Job, func(string)) (agents.Found, error) {
		tests++
		return agents.Found{Can: protocol.Can{Tools: protocol.Does, Asks: protocol.Does, Resume: protocol.Does, Steer: protocol.Untried, Limit: protocol.Untried}}, nil
	})
	r.person.Answers <- ask.Yes
	if _, err := r.install("--sandbox", "off"); err != nil {
		t.Fatal(err)
	}
	has(t, r.must("agents"), "Found here, not turned on:\n  Quill: outpost agents on quill\n    "+settings.Line([]string{program, "acp"}))
	if _, err := r.do("agents", "test", "quill"); err == nil || !strings.Contains(err.Error(), "agents on quill") {
		t.Error(err)
	}
	r.person.Answers <- ask.No
	if _, err := r.do("agents", "on", "quill"); err == nil || tests != 0 {
		t.Errorf("after a no: %v, %d tests", err, tests)
	}
	r.person.Answers <- ask.Yes
	has(t, r.must("agents", "on", "quill"), "Quill is turned on")
	if said := r.must("agents"); strings.Contains(said, "Found here") || tests != 1 {
		t.Errorf("%d tests, and:\n%s", tests, said)
	}
	asked := r.person.Asked()
	prompt := asked[len(asked)-1]
	if prompt.Yes != "Test it" || prompt.No != "No" {
		t.Errorf("%+v", prompt)
	}
	has(t, prompt.Text, "The command runs with your user account’s permissions", "can read or change files outside your project folder", "Choose “Test it” to run the command shown above now", "If it passes, Outpost enables Quill for CloudReady chats", "Choose “No” to cancel")
	if !noSandbox() {
		has(t, prompt.Text, "The Outpost sandbox is off")
	}

	r.must("agents", "remove", "quill")
	r.must("stop")
	r.service.over.Wait()
	r.person.Answers <- ask.Yes
	has(t, r.must("agents", "on", "quill"), "tested before its first chat")
	asked = r.person.Asked()
	prompt = asked[len(asked)-1]
	if prompt.Yes != "Add it" || prompt.No != "No" {
		t.Errorf("%+v", prompt)
	}
	has(t, prompt.Text, "Outpost is not running", "Choose “Add it” to save the command shown above for Quill", "Outpost will test it before its first CloudReady chat", "Choose “No” to cancel")
	if _, err := r.do("agents", "test", "quill"); err == nil || !strings.Contains(err.Error(), "outpost start") {
		t.Error(err)
	}
	if tests != 1 {
		t.Errorf("%d tests without Outpost", tests)
	}
}

// tests is what comes of a test of the Outpost that runs.
func (r *trial) tests(f func(context.Context, agents.Job, func(string)) (agents.Found, error)) {
	r.service.app.Runner = fake.Tester{Runner: &fake.Runner{}, Tests: f}
}

func TestFreshStartupDiscoveryDoesNotChooseAnAgent(t *testing.T) {
	for _, desktop := range []bool{false, true} {
		t.Run(map[bool]string{false: "ssh", true: "desktop"}[desktop], func(t *testing.T) {
			r := set(t)
			var probes atomic.Int32
			found := make(chan struct{}, 1)
			r.service.app.Look = func(context.Context, settings.Kind) (string, error) {
				probes.Add(1)
				return "", nil
			}
			r.Find = func([]settings.Kind) []settings.Kind {
				select {
				case found <- struct{}{}:
				default:
				}
				return []settings.Kind{{ID: "codex", Name: "Codex", Way: settings.WayCodex, Command: []string{"codex", "app-server"}, Can: settings.Untried()}}
			}
			r.service.app.Find = r.Find
			if desktop {
				r.Icon = &opens{fronts: make(chan string, 1)}
				r.service.app.Icon = r.Icon
				r.must("open") // desktop startup saves settings before connecting
			} else {
				if _, err := r.Store.Change(func(*settings.Settings) error { return nil }); err != nil {
					t.Fatal(err)
				}
				r.must("start")
			}
			select {
			case <-found:
			case <-time.After(5 * time.Second):
				t.Fatal("startup did not discover agents")
			}
			all, err := r.Store.Kinds()
			if err != nil || settings.KindOf(all, "") != nil || probes.Load() != 0 {
				t.Fatalf("discovery chose or probed an agent: %+v, %d probes, %v", all, probes.Load(), err)
			}
			has(t, r.must("agents"), "No agent is enabled", "Claude Code: Off", "outpost agents on codex")
		})
	}
}

func TestTurnOnDetectedKnownAgentWithYes(t *testing.T) {
	for _, args := range [][]string{{"gemini", "-y"}, {"gemini", "--yes"}, {"-y", "gemini"}, {"--yes", "Gemini CLI"}, {"antigravity", "-y"}, {"antigravity", "--yes"}, {"-y", "antigravity"}, {"--yes", "Antigravity CLI"}} {
		id, name, executable := "gemini", "Gemini CLI", "gemini"
		if strings.Contains(strings.Join(args, " "), "ntigravity") {
			id, name, executable = "antigravity", "Antigravity CLI", "agy"
		}
		for _, state := range []string{"running", "stopped", "failed", "website allowed", "website denied"} {
			t.Run(strings.Join(args, " ")+"/"+state, func(t *testing.T) {
				fake.Holds(t)
				r := set(t)
				program := filepath.Join(filepath.Dir(r.Folder), executable)
				if runtime.GOOS == "windows" {
					program += ".exe"
				}
				if err := os.WriteFile(program, []byte("#!/usr/bin/env node\n"), 0o700); err != nil {
					t.Fatal(err)
				}
				t.Setenv("PATH", filepath.Dir(program)+string(os.PathListSeparator)+os.Getenv("PATH"))
				r.Find, r.service.app.Find = known.Find, known.Find
				r.service.app.Desktop = fake.NewPerson()
				var tests atomic.Int32
				website := strings.HasPrefix(state, "website")
				fails := state == "failed" || state == "website denied"
				r.tests(func(_ context.Context, job agents.Job, _ func(string)) (agents.Found, error) {
					tests.Add(1)
					if website && !slices.Contains(job.Kind.Websites, "api.gemini.example") {
						return agents.Found{Refused: []string{"api.gemini.example"}}, errors.New("no connection")
					}
					if state == "failed" {
						return agents.Found{}, &agents.Failure{Reason: protocol.NotLoggedIn, Err: errors.New("no login")}
					}
					return agents.Found{Version: "1.2", Can: protocol.Can{Tools: protocol.Does, Asks: protocol.Does, Resume: protocol.Does, Steer: protocol.Untried, Limit: protocol.Untried}}, nil
				})
				r.person.Answers <- ask.Yes
				if _, err := r.install("--sandbox", "off"); err != nil {
					t.Fatal(err)
				}
				if state == "stopped" {
					r.must("stop")
					r.service.over.Wait()
				}
				before, _ := r.Store.Load()
				asked := len(r.person.Asked())
				r.Desktop = ask.Nobody{}
				if _, err := r.do("agents", "on", id); err == nil || tests.Load() != 0 {
					t.Fatal("agent ran without confirmation or an explicit yes flag")
				}
				if website {
					r.Desktop = r.person
					if state == "website allowed" {
						r.person.Answers <- ask.Yes
					} else {
						r.person.Answers <- ask.No
					}
				}
				said, err := r.do(append([]string{"agents", "on"}, args...)...)
				if fails {
					if err == nil {
						t.Fatal("failed test enabled Gemini")
					}
					if state == "failed" {
						has(t, said, name+" isn’t logged in")
					}
				} else if err != nil {
					t.Fatalf("%v\n%s", err, said)
				}
				all, err := r.Store.Kinds()
				if err != nil {
					t.Fatal(err)
				}
				gemini := settings.KindOf(all, id)
				if fails {
					if gemini != nil {
						t.Fatalf("failed agent was saved: %+v", gemini)
					}
				} else if gemini == nil || !gemini.On || !gemini.First {
					t.Fatalf("agent was not enabled as the first choice: %+v", all)
				}
				wantTests := int32(1)
				if website {
					questions := r.person.Asked()
					if len(questions) != asked+1 || questions[asked].Yes != "Allow" {
						t.Fatalf("website permission was not asked: %+v", questions[asked:])
					}
					has(t, questions[asked].Title, "api.gemini.example")
					asked++
					if state == "website allowed" {
						wantTests = 2
						if !slices.Equal(gemini.Websites, []string{"api.gemini.example"}) {
							t.Fatalf("unexpected website access: %+v", gemini.Websites)
						}
					}
				}
				if state == "stopped" {
					wantTests = 0
					has(t, said, "tested before its first chat")
					if gemini.Version != "" || gemini.Tested != nil {
						t.Fatalf("untested agent marked tested: %+v", gemini)
					}
				}
				if tests.Load() != wantTests || len(r.person.Asked()) != asked {
					t.Fatalf("tests = %d, questions = %d", tests.Load(), len(r.person.Asked())-asked)
				}
				after, _ := r.Store.Load()
				if !reflect.DeepEqual(before, after) {
					t.Fatal("enabling an agent changed permissions or other settings")
				}
			})
		}
	}
}

func TestAgentYesRejectsCustomCommandsAndOtherActions(t *testing.T) {
	r := set(t)
	r.Find = func([]settings.Kind) []settings.Kind {
		return []settings.Kind{
			{ID: "quill", Name: "Quill", Command: []string{"quill", "acp"}},
			{ID: "gemini", Name: "Gemini CLI", Command: []string{"gemini", "--acp", "--custom"}},
			{ID: "spoof", Name: "Spoof", Command: []string{"gemini", "--acp"}},
			{ID: "antigravity", Name: "Antigravity CLI", Command: []string{"agy", "acp", "--custom"}},
			{ID: "agy-lookalike", Name: "Antigravity CLI", Command: []string{"agy", "acp"}},
		}
	}
	if _, err := r.Store.Change(func(*settings.Settings) error { return nil }); err != nil {
		t.Fatal(err)
	}
	before, _ := r.Store.Kinds()
	for _, args := range [][]string{
		{"on", "antigravity", "-y"}, {"on", "agy-lookalike", "--yes"}, {"on", "quill", "-y"}, {"on", "gemini", "--yes"}, {"on", "spoof", "-y"}, {"on", "missing", "--yes"},
		{"on", "claude-code", "-y"}, {"on", "--yes"}, {"on", "gemini", "extra", "-y"},
		{"on", "gemini", "--unknown"}, {"on", "gemini", "--yes=invalid"},
		{"add", "Gemini", "--yes", "--", "gemini", "--acp"}, {"add", "Quill", "-y", "--", "quill", "acp"},
		{"off", "claude-code", "-y"}, {"first", "claude-code", "--yes"}, {"remove", "claude-code", "-y"}, {"test", "gemini", "--yes"},
	} {
		if _, err := r.do(append([]string{"agents"}, args...)...); err == nil {
			t.Errorf("accepted %q", args)
		}
	}
	after, _ := r.Store.Kinds()
	if !reflect.DeepEqual(before, after) || len(r.person.Asked()) != 0 {
		t.Fatal("invalid command changed agents or asked for approval")
	}
	has(t, r.must("agents", "help"), "[-y | --yes]", "skips only the add confirmation", "permission questions still apply")
}

func TestStatusProbeDoesNotCheckUpdatesOrReadSettings(t *testing.T) {
	home := t.TempDir()
	t.Setenv("OUTPOST_TRIAL_STATUS", "1")
	t.Setenv("OUTPOST_HOME", home)
	var text strings.Builder
	a := App{Store: settings.Store{Folder: home}, Out: &text, Version: "1.0.0", Newest: func(context.Context) (string, error) { t.Error("unexpected update check"); return "", nil }}
	if err := a.status(t.Context(), nil); err != nil || !strings.Contains(text.String(), "Not set up") {
		t.Fatal(err, text.String())
	}
	if err := os.WriteFile(filepath.Join(home, "unexpected"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if a.status(t.Context(), nil) == nil {
		t.Fatal("accepted nonempty home")
	}
	t.Setenv("OUTPOST_HOME", "relative")
	if a.status(t.Context(), nil) == nil {
		t.Fatal("accepted relative home")
	}
}

func TestGeminiDiscoveryNoticeRequiresRecognizedCommand(t *testing.T) {
	for _, test := range []struct {
		kind   settings.Kind
		notice bool
	}{
		{settings.Kind{ID: "gemini", Name: "Gemini CLI", Command: []string{"gemini", "--acp"}}, true},
		{settings.Kind{ID: "antigravity", Name: "Antigravity CLI", Command: []string{"agy", "acp"}}, false},
		{settings.Kind{ID: "gemini", Name: "Gemini CLI", Command: []string{"quill", "acp"}}, false},
		{settings.Kind{ID: "custom", Name: "Gemini CLI", Command: []string{"quill", "acp"}}, false},
		{settings.Kind{ID: "custom", Name: "Gemini model", Command: []string{"agy", "acp"}}, false},
	} {
		t.Run(test.kind.ID+"/"+test.kind.Command[0], func(t *testing.T) {
			r := set(t)
			r.Find = func([]settings.Kind) []settings.Kind { return []settings.Kind{test.kind} }
			said := r.must("agents")
			if strings.Contains(said, known.GeminiTerminalNotice) != test.notice {
				t.Fatal(said)
			}
			has(t, said, "outpost agents on "+test.kind.ID, settings.Line(test.kind.Command), "Ask your agent to add "+test.kind.Name)
		})
	}
}
