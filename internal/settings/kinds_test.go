package settings

import (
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

func TestClaudeCodeIsAlwaysThere(t *testing.T) {
	s := Store{filepath.Join(t.TempDir(), "outpost")}
	all, err := s.Kinds()
	if err != nil || len(all) != 1 || all[0].ID != protocol.ClaudeCode || !all[0].On || !all[0].First || !all[0].Others {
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
	if err != nil || len(all) != 2 || KindOf(all, "").ID != protocol.ClaudeCode || KindOf(all, "my-quill").Name != "My Quill" || KindOf(all, "other") != nil {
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
