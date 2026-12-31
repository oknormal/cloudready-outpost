package claude

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestHeadlessLoginFailure(t *testing.T) {
	got := notLoggedIn().Error()
	for _, want := range []string{"claude auth login", "Outpost machine", "another device", "paste the returned code"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q: %s", want, got)
		}
	}
}

func TestBehindTheScriptOfNpm(t *testing.T) {
	npm := t.TempDir()
	script, real := filepath.Join(npm, "claude.CMD"), filepath.Join(npm, "node_modules", "@anthropic-ai", "claude-code", "bin", "claude.exe")
	if got := behindScript(script); got != script {
		t.Error("with nothing behind it:", got)
	}
	if err := os.MkdirAll(filepath.Dir(real), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(real, nil, 0o700); err != nil {
		t.Fatal(err)
	}
	if got := behindScript(script); got != real {
		t.Error(got)
	}
	if other := filepath.Join(npm, "claude.exe"); behindScript(other) != other {
		t.Error("a program is taken as it is")
	}
}

func TestFindPrefersCommandName(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix executable fixture")
	}
	home, bin := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", bin)
	fallback := filepath.Join(home, ".local", "bin", "claude")
	if err := os.MkdirAll(filepath.Dir(fallback), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fallback, []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	fallback, err := filepath.EvalSymlinks(fallback)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := find(); err != nil || got != fallback {
		t.Fatalf("fallback: %q, %v", got, err)
	}
	wrapper := filepath.Join(bin, "claude")
	if err := os.WriteFile(wrapper, []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	if got, err := find(); err != nil || got != "claude" {
		t.Fatalf("PATH: %q, %v", got, err)
	}
	wrapper, err = filepath.EvalSymlinks(wrapper)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := Installed(); err != nil || got != wrapper {
		t.Fatalf("terminal process identity: %q, %v", got, err)
	}
}
