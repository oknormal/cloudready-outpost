package remote

import (
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/fake/hub"
)

func TestWhichServerIsGitHub(t *testing.T) {
	r := set(t, func(r *try) {
		home := os.Getenv("HOME")
		hub.Git(t, r.folder, "config", "--global", "url.git@github.com:.insteadOf", "gh:")
		os.MkdirAll(home+"/.ssh", 0o700)
		os.WriteFile(home+"/.ssh/config", []byte("Host github-work\n\tHostName github.com\n"), 0o600)
		os.MkdirAll(home+"/.config/gh", 0o700)
		os.WriteFile(home+"/.config/gh/hosts.yml", []byte("github.com:\n    users:\n        sam:\n    user: sam\n\"git.corp.example\":\n    user: sam\n"), 0o600)
		// ssh goes by the home folder of the account, and not by HOME
		if ssh, err := exec.LookPath("ssh"); err == nil {
			tools := t.TempDir()
			os.WriteFile(tools+"/ssh", []byte("#!/bin/sh\nexec "+ssh+" -F "+home+"/.ssh/config \"$@\"\n"), 0o755)
			t.Setenv("PATH", tools+":"+os.Getenv("PATH"))
		}
	})
	t.Setenv("GH_CONFIG_DIR", "")
	t.Setenv("GH_HOST", "git.other.example")
	// gh would send this to each of them
	t.Setenv("GH_ENTERPRISE_TOKEN", "the-token")
	for address, want := range map[string]string{
		"git@github.com:sam/shop.git": "github.com", "gh:sam/shop.git": "github.com", "ssh://git@ssh.github.com:443/sam/shop.git": "github.com", "https://www.github.com/sam/shop": "github.com",
		"https://GitHub.com/sam/shop": "github.com", "https://corp.ghe.com/sam/shop.git": "corp.ghe.com", "git@git.corp.example:sam/shop.git": "git.corp.example",
		"https://git.other.example/sam/shop.git": "git.other.example", "git@github-work:sam/shop.git": "github.com",
		"https://github-work/sam/shop.git": "", "git@gitlab.com:sam/shop.git": "", "https://bitbucket.org/sam/shop.git": "", "https://evil.example/sam/shop.git": "", "https://users/sam/shop.git": "",
		"https://evilghe.com/sam/shop.git": "", "https://github.localhost/sam/shop.git": "",
	} {
		if _, err := exec.LookPath("ssh"); err != nil && strings.HasPrefix(address, "git@github-work") {
			continue
		}
		if want != "" {
			want += "/sam/shop"
		}
		if got, err := r.onHub(t.Context(), address); got != want || (err == nil) != (want != "") {
			t.Errorf("%s: %q %v", address, got, err)
		}
	}
}

// From a fork: the branch is in me/shop, and the pull request goes into sam/shop.
func TestPullRequestFromAFork(t *testing.T) {
	r := set(t, func(r *try) { hub.Git(t, r.folder, "remote", "add", "upstream", "git@github.com:sam/shop.git") })
	program(t, `{}`)
	a, err := r.PullRequest(t.Context(), "", "upstream", "me:feature", "main", "t", "b", false)
	if err != nil || !strings.HasPrefix(a.Exact, "gh pr create --repo github.com/sam/shop --head me:feature ") {
		t.Fatal(a, err)
	}
	for _, head := range []string{"me:", ":feature", "-x:feature", "me:-f", "a b:c", "me:you:feature"} {
		if a, err := r.PullRequest(t.Context(), "", "upstream", head, "main", "t", "b", false); err == nil {
			t.Errorf("%q: %s", head, a.Exact)
		}
	}
	if _, err := r.Push(t.Context(), "", "origin", "me:feature", false); err == nil {
		t.Error("it was pushed")
	}
}
