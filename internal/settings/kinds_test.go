package settings

import (
	"encoding/json/v2"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/protocol"
)

// aProgram makes something that can be started, in the home folder of a test.
func aProgram(t *testing.T, path string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		path += ".exe"
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("#!/usr/bin/env node\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestFreshAgentsAreOff(t *testing.T) {
	s := Store{filepath.Join(t.TempDir(), "outpost")}
	all, err := s.Kinds()
	if err != nil || len(all) != 1 || all[0].ID != protocol.ClaudeCode || all[0].On || all[0].First || all[0].Others {
		t.Fatalf("%+v %v", all, err)
	}
	if _, err := os.Stat(s.Folder); err == nil {
		t.Error("looking made something")
	}
}

func TestAddedAgent(t *testing.T) {
	home := resolved(t.TempDir())
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	s := Store{filepath.Join(home, ".config", "cloudready-outpost")}
	program := aProgram(t, filepath.Join(home, "bin", "quill"))
	if err := os.MkdirAll(filepath.Join(home, ".quill"), 0o700); err != nil {
		t.Fatal(err)
	}
	quill, err := s.NewKind("My Quill", WayACP, []string{"bin/" + filepath.Base(program), "serve", "--acp; rm -rf ~"}, "~/.quill", home)
	if err != nil {
		t.Fatal(err)
	}
	if quill.ID != "my-quill" || !slices.Equal(quill.Command, []string{program, "serve", "--acp; rm -rf ~"}) || !slices.Equal(quill.Login, []string{filepath.Join(home, ".quill")}) || quill.Others || quill.First {
		t.Fatalf("%+v", quill)
	}
	if quill.Can.Asks != protocol.Untried {
		t.Error("nobody tried it")
	}
	add := func(all []Kind) ([]Kind, error) { return append(all, quill), nil }
	if _, err := s.ChangeKinds(add); err != nil {
		t.Fatal(err)
	}
	all, err := s.Kinds()
	if err != nil || len(all) != 2 || KindOf(all, "").ID != "my-quill" || KindOf(all, "my-quill").Name != "My Quill" || KindOf(all, "other") != nil {
		t.Fatalf("%+v %v", all, err)
	}
	if _, err := s.ChangeKinds(add); err == nil {
		t.Error("it is there twice")
	}
	// Without the first, the next one is it
	all, err = s.ChangeKinds(func(all []Kind) ([]Kind, error) { all[0].On = false; return all, nil })
	if err != nil || KindOf(all, "").ID != "my-quill" {
		t.Fatalf("%+v %v", all, err)
	}
	if err := os.WriteFile(s.kinds(), []byte(`{"version":1,"agents":[{"id":"x","shell":"rm"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Kinds(); err == nil || !strings.Contains(err.Error(), "is broken") {
		t.Error(err)
	}
	if err := s.Remove(); err != nil {
		t.Error(err)
	}
	if _, err := os.Stat(s.Folder); err == nil {
		t.Error("the list of agents stayed")
	}
}

// How a command that takes a message and prints the answer gets it.
func TestHowAMessageGetsThere(t *testing.T) {
	home := resolved(t.TempDir())
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	s := Store{filepath.Join(home, ".config", "cloudready-outpost")}
	program := aProgram(t, filepath.Join(home, "bin", "quill"))
	for _, one := range []struct {
		command []string
		found   Message
		takes   Message
		argv    string // without the program
		reads   bool
	}{
		{[]string{"-p"}, "", "", "-p|a {message} $(b)", false},
		{[]string{"-p"}, AsWord, AsWord, "-p|a {message} $(b)", false},
		{[]string{"-p"}, OnInput, OnInput, "-p", true},
		{[]string{"-p", AnInput}, "", OnInput, "-p", true},
		{[]string{"--text=" + AWord, "--once"}, OnInput, AsWord, "--text=a {message} $(b)|--once", false},
	} {
		k, err := s.NewKind("Quill", WayACP, append([]string{program}, one.command...), "", home)
		if err != nil {
			t.Fatal(err)
		}
		if said := one.command[len(one.command)-1] == AnInput || strings.Contains(one.command[0], AWord); (k.Way == WayReplies) != said {
			t.Errorf("%v: %s", one.command, k.Way)
		}
		k.Message = one.found
		before := slices.Clone(k.Command)
		argv, input := k.With("a {message} $(b)")
		if k.Takes() != one.takes || strings.Join(argv[1:], "|") != one.argv || argv[0] != program || (input != nil) != one.reads || one.reads && *input != "a {message} $(b)" || !slices.Equal(k.Command, before) {
			t.Errorf("%v: %q %q %v", one.command, k.Takes(), argv, input)
		}
	}
	for _, bad := range [][]string{{AnInput, "-p"}, {AWord, AnInput}} {
		if k, err := s.NewKind("Quill", WayACP, append([]string{program}, bad...), "", home); err == nil {
			t.Errorf("%+v", k)
		}
	}
}

// Whoever writes in the chat would run commands with these.
func TestAMessageIsNoScript(t *testing.T) {
	for command, is := range map[string]bool{
		"bash -c {message}": true, "/bin/sh -lc ask {message}": false, "sh -lc {message}": true, "bash -o pipefail -c x{message}": true, "env A=b bash -c {message}": true,
		"python3 -c {message}": true, "node -e {message}": true, "node --eval={message}": true, "perl -e{message}": true, "deno eval {message}": true, "awk {message}": true,
		"cmd.exe /c ask {message}": true, "powershell -NoProfile -Command ask {message}": true, "ssh there ask {message}": true, "powershell ask {message}": true, "pwsh -NoProfile -File ask.ps1 {message}": false, "docker exec it sh -c {message}": true,
		"node cli.js -p {message}": false, "node --no-warnings ./cli.js -p {message}": false, "python -m aider -c {message}": false, "quill -p {message}": false, "quill -c {message}": false,
		"bash ask.sh -c {message}": false, "bash -c ask_" + "it -- {message}": false, "powershell -File ask.ps1 -c {message}": false, "aider --yes-always --message {message}": false, "bun run ask -p {message}": false,
		"script -qc ask_{message} log": true, "script log -c {message}": true, "wsl ask {message}": true, "wsl -e ask {message}": false, "pwsh -WorkingDirectory x -Command ask {message}": true,
		"bash --rcfile f -ic {message}": true, "bash -c -l {message}": true, "bash -c -- {message}": true, "su bob -c {message}": true, "tmux new-session ask_{message}": true, "nix-shell -p x --run {message}": true,
		"npx -c {message}": true, "npx aider -c {message}": false, "env -S ask_{message}": true, "env A=b ask -S {message}": false, "flock f -c {message}": true, "mksh -c {message}": true, "rbash -c {message}": true,
		"cmd /s/c {message}": true, "cmd /d /s /c ask {message}": true, "node --env-file .env -e {message}": true, "docker run --rm node -e {message}": true, "timeout --foreground 5 bash -c {message}": true,
		"perl -ne {message}": true, "python -uc {message}": true, "bash {message}": true, "bun exec ask_{message}": true, "hold --tty bash -c {message}": true,
		"sh -c ask -- -p {message}": false, "bash -lc ask agent -p {message}": false, "quill --shell bash -p {message}": false, "quill --sandbox node -p {message}": false, "bash -e ./ask.sh -p {message}": false,
		"python -u ask -p {message}": false, "powershell -f ask.ps1 {message}": false, "pwsh -CommandWithArgs ask {message}": false, "pwsh -CommandWithArgs ask_{message}": true, "quill watch {message}": false,
		"node -e x {message}": false, "python3 -X utf8 ask.py -c {message}": false,
		"perl -MEncode -e {message}": true, "ruby -rdate -e {message}": true, "npx -p x -c {message}": true, "docker run --entrypoint sh img -c {message}": true, "tsx -e {message}": true, "env -u X -S {message}": true,
		"expect -c {message}": true, "groovy -e {message}": true, "make ask MSG={message}": true, "docker run --entrypoint quill img -c {message}": false,
		"docker run --entrypoint=sh img -c {message}": true, "docker run --entrypoint=/bin/bash img -lc {message}": true, "docker run --entrypoint=quill img -c {message}": false, "docker run --rm bash -c {message}": true,
		"docker run --rm python -c {message}": true, "npx ask --shell bash -p {message}": false, "vim -c {message}": true, "nvim --cmd {message}": true, "emacs --batch --eval {message}": true, "erl -noshell -eval {message}": true,
		"iex -e {message}": true, "R -e {message}": true,
		"awk -v m={message} prog": false, "node --inspect a.js {message}": false, "node --experimental-strip-types agent.ts {message}": false, "bun --bun quill {message}": false, "node --title x cli.js {message}": false,
	} {
		if got := isCode(strings.Fields(command)) >= 0; got != is {
			t.Errorf("%s: %v", command, got)
		}
	}
}

func TestWhatIsNoAgent(t *testing.T) {
	home := resolved(t.TempDir())
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	s := Store{filepath.Join(home, ".config", "cloudready-outpost")}
	program := aProgram(t, filepath.Join(home, "bin", "quill"))
	for _, d := range []string{".quill", ".aws", ".config/quill", ".config/gh", ".config/cloudready-outpost", "real/quill", ".claude/quill"} {
		if err := os.MkdirAll(filepath.Join(home, d), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(home, ".quill.json"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		if err := os.Symlink(filepath.Join(home, "real", "quill"), filepath.Join(home, ".linked")); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(home, "real"), filepath.Join(home, ".above")); err != nil {
			t.Fatal(err)
		}
	}
	for _, login := range []string{"~", "/", "/etc", "~/.aws", "~/.config", "~/.config/gh", "~/.config/cloudready-outpost", "~/.linked", "~/.above/quill", "~/.claude/quill", "~/.nothing", "~/.quill.json", filepath.Dir(home)} {
		if _, err := s.NewKind("Quill", WayACP, []string{program}, login, home); err == nil {
			t.Errorf("%s can be the folder of an agent", login)
		}
	}
	if _, err := s.NewKind("Quill", WayACP, []string{program}, "~/.config/quill", home); err != nil {
		t.Error(err)
	}
	for _, name := range []string{"", "   ", "…", "two\nlines", "\u202equill", strings.Repeat("a", 41), "Claude Code"} {
		if k, err := s.NewKind(name, WayACP, []string{program}, "", home); err == nil {
			t.Errorf("%q can be a name: %+v", name, k)
		}
	}
	for _, command := range [][]string{nil, {""}, {"there-is-no-such-program"}, {filepath.Join(home, ".quill")}, {filepath.Join(home, ".quill.json")}} {
		if runtime.GOOS == "windows" && len(command) == 1 && strings.HasSuffix(command[0], ".json") {
			continue
		}
		if _, err := s.NewKind("Quill", WayACP, command, "", home); err == nil {
			t.Errorf("%q can be a command", command)
		}
	}
}

func TestCommandNamesStayOnPATH(t *testing.T) {
	first, second := t.TempDir(), t.TempDir()
	program := aProgram(t, filepath.Join(first, "quill"))
	other := aProgram(t, filepath.Join(second, "quill"))
	t.Setenv("PATH", first)
	store := Store{Folder: filepath.Join(t.TempDir(), "outpost")}
	args := []string{"quill", "--flag=a b", "$(literal)"}
	kind, err := store.NewKind("Quill", WayACP, args, "", t.TempDir())
	if err != nil || !slices.Equal(kind.Command, args) {
		t.Fatalf("command changed: %+v, %v", kind, err)
	}
	if _, err := store.ChangeKinds(func(all []Kind) ([]Kind, error) { return append(all, kind), nil }); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", second)
	all, err := store.Kinds()
	if err != nil || !slices.Equal(all[1].Command, args) {
		t.Fatalf("saved command changed: %+v, %v", all, err)
	}
	if got, err := Program(all[1].Command[0], ""); err != nil || got != other {
		t.Fatalf("PATH did not resolve again: %q, %v", got, err)
	}
	kind, err = store.NewKind("Explicit", WayACP, []string{program, "--custom"}, "", "")
	if err != nil || !slices.Equal(kind.Command, []string{program, "--custom"}) {
		t.Fatalf("explicit path changed: %+v, %v", kind, err)
	}
	// A saved name may be temporarily unavailable, but relative paths must not
	// acquire the working directory of a later test or launch.
	for _, command := range []string{"not-installed", "./quill", "bin/quill", "../quill", ""} {
		k := Kind{ID: "test", Name: "Test", Way: WayACP, Command: []string{command}, Can: Untried()}
		if err := checkKinds(tidied([]Kind{k})); (err == nil) != (command == "not-installed") {
			t.Errorf("saved command %q: %v", command, err)
		}
	}
}

func TestFreshSettingsKeepAgentsNeutral(t *testing.T) {
	for _, before := range []bool{false, true} {
		t.Run(fmt.Sprint(before), func(t *testing.T) {
			s := Store{filepath.Join(t.TempDir(), "outpost")}
			if before {
				if _, err := s.ChangeKinds(func(all []Kind) ([]Kind, error) { return all, nil }); err != nil {
					t.Fatal(err)
				}
			}
			for range 2 { // initial settings, then a restart/settings change
				if _, err := s.Change(func(*Settings) error { return nil }); err != nil {
					t.Fatal(err)
				}
				all, err := s.Kinds()
				if err != nil || KindOf(all, "") != nil || all[0].On || all[0].Others {
					t.Fatalf("fresh install enabled an agent: %+v, %v", all, err)
				}
			}
		})
	}
}

func TestLegacyAgentSettingsStayEnabled(t *testing.T) {
	s := Store{t.TempDir()}
	// An installation from before agents.json existed.
	data, err := json.Marshal(Defaults())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(s.File(), data, 0o600); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		all, err := s.Kinds()
		if err != nil || len(all) != 1 || !all[0].On || !all[0].First || !all[0].Others {
			t.Fatalf("legacy choice lost: %+v, %v", all, err)
		}
		if _, err := s.ChangeKinds(func(all []Kind) ([]Kind, error) { return all, nil }); err != nil {
			t.Fatal(err)
		}
	}
}

func TestExplicitAgentListDoesNotEnableClaude(t *testing.T) {
	for _, withClaude := range []bool{false, true} {
		s := Store{t.TempDir()}
		all := []Kind{{ID: "codex", Name: "Codex", Way: WayCodex, Command: []string{"codex", "app-server"}, On: true, First: true, Can: Untried()}}
		if withClaude {
			all = append(all, claudeCode())
		}
		data, err := json.Marshal(kept{Version: 1, Agents: all})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(s.kinds(), data, 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Change(func(*Settings) error { return nil }); err != nil {
			t.Fatal(err)
		}
		got, err := s.Kinds()
		if err != nil || KindOf(got, "").ID != "codex" || KindOf(got, protocol.ClaudeCode).On {
			t.Fatalf("explicit choice changed: %+v, %v", got, err)
		}
	}
}
