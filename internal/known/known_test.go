package known

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/settings"
)

func TestOf(t *testing.T) {
	for want, commands := range map[string][][]string{
		"opencode": {{"/usr/bin/opencode", "acp"}, {`/x/OpenCode.exe`, "acp"}, {"/usr/bin/npx", "-y", "opencode-ai@1.2.3", "acp"}},
		"gemini":   {{"/usr/bin/npx", "@google/gemini-cli", "--acp"}, {"/usr/bin/npx", "@google/gemini-cli@latest"}},
		"":         {{"/usr/bin/quill", "acp"}, {"/usr/bin/quill", "/home/sam/opencode"}, {}},
	} {
		for _, c := range commands {
			got := ""
			if a := Of(settings.Kind{Command: c}); a != nil {
				got = a.ID
			}
			if got != want {
				t.Errorf("%q is %q, not %q", c, got, want)
			}
		}
	}
}

func TestRuns(t *testing.T) {
	one := settings.Kind{Command: []string{"/usr/bin/opencode"}}
	if got := Runs([]settings.Kind{{}, one, one}); !slices.Equal(got, Agents[0].Runs) {
		t.Error(got)
	}
}

func TestAgents(t *testing.T) {
	ids, programs := []string{}, []string{}
	for _, a := range Agents {
		if slices.Contains(ids, a.ID) || a.ID != strings.ToLower(a.ID) || a.Name == "" || len(a.Programs) == 0 {
			t.Error(a)
		}
		ids = append(ids, a.ID)
		for _, p := range a.Programs {
			if slices.Contains(programs, p) || p != strings.ToLower(p) {
				t.Error(p)
			}
			programs = append(programs, p)
		}
		for _, p := range slices.Concat(a.Runs, a.Login, a.ReadOnly) {
			if p = strings.TrimSuffix(p, "/*"); !filepath.IsLocal(p) || filepath.Clean(p) != filepath.FromSlash(p) {
				t.Error(p)
			}
		}
		for _, e := range slices.Concat(a.Env, a.Asks) {
			if name, value, _ := strings.Cut(e, "="); name == "" || value == "" {
				t.Error(e)
			}
		}
	}
}

func TestFind(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("programs have no x there")
	}
	home, first, second := t.TempDir(), t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", first+string(os.PathListSeparator)+second)
	put := func(mode os.FileMode, path ...string) string {
		file := filepath.Join(path...)
		if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte("#!/bin/sh\ntouch "+filepath.Join(home, "started")+"\n"), mode); err != nil {
			t.Fatal(err)
		}
		return file
	}
	put(0o700, second, "gemini")
	opencode := put(0o700, home, ".opencode/bin/opencode")
	put(0o600, home, ".local/bin/goose") // no program
	put(0o700, home, "go/bin/goose")     // another one
	put(0o700, home, ".cargo/bin/bob")
	put(0o700, first, "codex")
	put(0o700, first, "quill")
	commands := func(has ...settings.Kind) (list []string) {
		for _, k := range Find(has) {
			if k.On || k.Others || k.Way != Agents[slices.IndexFunc(Agents, func(a Agent) bool { return a.ID == k.ID })].Way && k.Way != settings.WayACP || k.Can != settings.Untried() {
				t.Errorf("%+v", k)
			}
			list = append(list, k.ID+": "+strings.Join(k.Command, " "))
		}
		return list
	}
	all := []string{"opencode: " + opencode + " acp", "codex: codex app-server", "gemini: gemini --acp"}
	if got := commands(); !slices.Equal(got, all) {
		t.Error(got)
	}
	// Whatever the person calls it, and wherever its program is
	if got := commands(settings.Kind{ID: "mine", Command: []string{"/x/opencode", "acp"}}); !slices.Equal(got, all[1:]) {
		t.Error(got)
	}
	if got := commands(settings.Kind{ID: "gemini", Command: []string{"/x/quill"}}); !slices.Equal(got, all[:2]) {
		t.Error(got)
	}
	if _, err := os.Stat(filepath.Join(home, "started")); err == nil {
		t.Error("it started one")
	}
}

func TestFiles(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	opencode := settings.Kind{Command: []string{"/usr/bin/opencode", "acp"}}
	login, readOnly := Files(opencode)
	if !slices.Contains(login, ".local/share/opencode") || !slices.Contains(readOnly, ".config/opencode/*") || NeedsFolder(opencode) {
		t.Error(login, readOnly)
	}
	quill := settings.Kind{Command: []string{"/usr/bin/quill"}}
	if login, readOnly := Files(quill); len(login)+len(readOnly) > 0 || !NeedsFolder(quill) {
		t.Error(login, readOnly)
	}
	quill.Login = []string{filepath.Join(home, ".quill")}
	if login, _ := Files(quill); !slices.Equal(login, []string{".quill"}) || NeedsFolder(quill) {
		t.Error(login)
	}
}

func TestEnvironment(t *testing.T) {
	opencode := settings.Kind{Command: []string{"/usr/bin/opencode", "acp"}}
	free, asks := Environment(opencode, false), Environment(opencode, true)
	if len(free) == 0 || len(asks) <= len(free) || slices.ContainsFunc(free, func(e string) bool { return strings.Contains(e, "permission") }) {
		t.Error(free, asks)
	}
	if got := Environment(settings.Kind{Command: []string{"/usr/bin/quill"}}, true); got != nil {
		t.Error(got)
	}
}

func TestGoogleSetup(t *testing.T) {
	k := settings.Kind{Way: settings.WayACP, Command: []string{"/opt/bin/agy", "acp"}}
	if got := HowToLogIn(k); !strings.Contains(got, "agy acp --login") || !strings.Contains(got, "personal Google Account") || !Speaks(k) {
		t.Fatal(got)
	}
	gemini := settings.Kind{Way: settings.WayACP, Command: []string{"gemini", "--acp"}}
	if got := HowToLogIn(gemini); got != headlessSetup || !Speaks(gemini) {
		t.Fatal(got)
	}
}

func TestTyped(t *testing.T) {
	for typed, want := range map[string]string{
		"/x/codex":                       "codex /x/codex app-server",
		"/x/codex exec --full-auto":      "acp /x/codex exec --full-auto",
		"/x/codex app-server --flag":     "codex /x/codex app-server --flag",
		"/x/codex-acp":                   "acp /x/codex-acp",
		"/x/quill acp":                   "acp /x/quill acp",
		"/x/npx @openai/codex something": "acp /x/npx @openai/codex something", // nobody knows how that starts it
	} {
		k, err := Typed(settings.Kind{Way: settings.WayACP, Command: strings.Fields(typed)})
		if err != nil {
			t.Error(err)
		}
		if got := string(k.Way) + " " + strings.Join(k.Command, " "); got != want {
			t.Errorf("%s: %s", typed, got)
		}
	}
}

func TestALoginIsForItsAgent(t *testing.T) {
	home, _ := filepath.EvalSymlinks(t.TempDir())
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	for _, one := range []struct {
		program, login string
		can            bool
	}{{"quill", ".codex", false}, {"quill", ".codex/quill", false}, {"quill", ".local/share", false}, {"quill", ".quill", true}, {"quill", ".config/goose", false}, {"quill", ".config/opencode/x", false}, {"goose", ".config/goose", true}, {"codex", ".codex", true}, {"codex-acp", ".codex", true}, {"codex", ".gemini", false}} {
		_, err := Typed(settings.Kind{Way: settings.WayACP, Command: []string{"/x/" + one.program}, Login: []string{filepath.Join(home, one.login)}})
		if (err == nil) != one.can {
			t.Error(one, err)
		}
	}
	for _, k := range []string{"codex", "codex-acp"} {
		if len(Hidden(settings.Kind{Command: []string{"/x/" + k}})) == 0 {
			t.Error(k, "reaches the Codex of the person")
		}
	}
}

func TestUnasked(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	codex, rules := settings.Kind{Command: []string{"/x/codex", "app-server"}}, filepath.Join(home, ".codex", "rules")
	if err := os.MkdirAll(rules, 0o700); err != nil {
		t.Fatal(err)
	}
	before := Unasked(codex)
	if err := os.WriteFile(filepath.Join(rules, "default.rules"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if got := Unasked(codex); len(got) != len(before)+1 || got[0] != filepath.Join(rules, "default.rules") {
		t.Error(got)
	}
	if got := Unasked(settings.Kind{Command: []string{"/x/quill"}}); got != nil {
		t.Error(got)
	}
}

func TestProgramPrefersPATHAndPreservesExplicitPaths(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix executable fixture")
	}
	home, bin := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", bin)
	fallback := filepath.Join(home, ".local", "bin", "gemini")
	if err := os.MkdirAll(filepath.Dir(fallback), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fallback, []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	if got, err := Program("gemini"); err != nil || got != fallback {
		t.Fatalf("fallback: %q, %v", got, err)
	}
	wrapper := filepath.Join(bin, "gemini")
	if err := os.WriteFile(wrapper, []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	if got, err := Program("gemini"); err != nil || got != wrapper {
		t.Fatalf("PATH wrapper: %q, %v", got, err)
	}
	if got := where("gemini"); got != "gemini" {
		t.Fatalf("discovery pinned %q", got)
	}
	if got, err := Program(fallback); err != nil || got != fallback {
		t.Fatalf("explicit path: %q, %v", got, err)
	}
	if _, err := Program(filepath.Join(home, "missing", "gemini")); err == nil {
		t.Fatal("missing explicit path silently used PATH")
	}
}

func TestProgramsOfNvm(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("nvm is another program there")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", t.TempDir())
	of := func(version string) string { return filepath.Join(home, ".nvm/versions/node", version, "bin/opencode") }
	for _, version := range []string{"v8.17.0", "v9.0.0", "v22.9.0", "v22.20.0"} {
		os.MkdirAll(filepath.Dir(of(version)), 0o700)
		if err := os.WriteFile(of(version), []byte("#!/bin/sh\n"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	found := Find(nil)
	if len(found) != 1 || found[0].Command[0] != of("v22.20.0") {
		t.Fatal(found)
	}
	// This path is saved, and a Node that the person removes takes it along
	os.RemoveAll(filepath.Dir(filepath.Dir(of("v22.20.0"))))
	if got, err := Program(found[0].Command[0]); err != nil || got != of("v22.9.0") {
		t.Error(got, err)
	}
	if got, err := Program(filepath.Join(home, "other/opencode")); err == nil {
		t.Error("only nvm does that", got)
	}
}
