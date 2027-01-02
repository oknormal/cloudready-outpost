package update

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

// gh is a program that writes what it was given into its folder, and then ends as it is told.
func gh(t *testing.T, ends string) (program, own string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the program for this test needs a shell")
	}
	own = t.TempDir()
	program = filepath.Join(own, "gh")
	if err := os.WriteFile(program, []byte("#!/bin/sh\nprintf '%s\\n' \"$@\" >said\n/usr/bin/env >env\n"+ends+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	return program, own
}

// A release only counts when it was made in this repository, by its workflow for releases, from this tag and on a computer of GitHub. What the person set for a gh
// of their own changes nothing about that.
func TestWhatIsAttested(t *testing.T) {
	for name, value := range map[string]string{"GH_HOST": "gh.example", "GH_TOKEN": "a login", "GITHUB_TOKEN": "a login", "GH_REPO": "other/one", "GH_CONFIG_DIR": "/home/config", "HTTPS_PROXY": "http://proxy.example"} {
		t.Setenv(name, value)
	}
	program, own := gh(t, "exit 0")
	if err := verify(t.Context(), program, own, "/of/outpost", "/of/bundle", "v0.7.0"); err != nil {
		t.Fatal(err)
	}
	read := func(name string) []string {
		data, err := os.ReadFile(filepath.Join(own, name))
		if err != nil {
			t.Fatal(err)
		}
		return strings.Split(strings.TrimSpace(string(data)), "\n")
	}
	said := read("said")
	if !slices.Equal(said[:3], []string{"attestation", "verify", "/of/outpost"}) {
		t.Error(said)
	}
	for option, value := range map[string]string{
		"--repo": "oknormal/cloudready-outpost", "--bundle": "/of/bundle", "--source-ref": "refs/tags/v0.7.0", "--signer-workflow": "oknormal/cloudready-outpost/.github/workflows/release.yml",
	} {
		if at := slices.Index(said, option); at < 0 || at+1 >= len(said) || said[at+1] != value {
			t.Errorf("%s isn't %s: %q", option, value, said)
		}
	}
	if !slices.Contains(said, "--deny-self-hosted-runners") {
		t.Error("anybody's computer counts:", said)
	}
	env := read("env")
	for _, line := range env {
		name, value, _ := strings.Cut(line, "=")
		if slices.Contains([]string{"GH_HOST", "GH_TOKEN", "GITHUB_TOKEN", "GH_REPO"}, name) || name == "GH_CONFIG_DIR" && !strings.HasPrefix(value, own) || name == "HOME" && value != own {
			t.Error("of the person:", line)
		}
	}
	if !slices.Contains(env, "HTTPS_PROXY=http://proxy.example") {
		t.Error("it can't get out:", env)
	}
}

func TestWhatIsNotAttested(t *testing.T) {
	program, own := gh(t, `echo "  no   attestation"; i=0; while [ $i -lt 400 ]; do printf ö; i=$((i+1)); done; exit 1`)
	err := verify(t.Context(), program, own, "/of/outpost", "/of/bundle", "v0.7.0")
	if !errors.Is(err, ErrRefused) || !strings.Contains(err.Error(), "no attestation ö") || !utf8.ValidString(err.Error()) || strings.Count(err.Error(), "ö") > 300 {
		t.Error(err)
	}
	if err := verify(t.Context(), filepath.Join(own, "gone"), own, "/of/outpost", "/of/bundle", "v0.7.0"); err == nil {
		t.Error("without the program nothing is attested")
	}
}
