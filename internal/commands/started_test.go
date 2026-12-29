package commands

import (
	"strings"
	"testing"
)

func TestStarted(t *testing.T) {
	for argv, want := range map[string]string{
		"/usr/bin/bash|-c|npm test && ls": "npm test && ls",
		"bash|-lc|ls":                     "ls",
		"zsh|-l|-i|-c|ls":                 "ls",
		"bash|-o|pipefail|-ec|ls":         "ls",
		"bash|-eo|pipefail|-c|ls":         "ls",
		"bash|--norc|--noprofile|-c|ls":   "ls",
		"bash|-c|$0|rm":                   "bash -c '$0' rm",
		"bash|--rcfile|x|-c|ls":           "bash --rcfile x -c ls",
		"bash|--init-file=x|-c|ls":        "bash '--init-file=x' -c ls",
		"/bin/sh|deploy.sh|now":           "sh deploy.sh now",
		"bash|-x|a b":                     "bash -x 'a b'",
		"/usr/bin/git|commit|-m|it's":     `git commit -m "it's"`,
		"bash":                            "",
		"bash|-i":                         "",
		"bash|-l|-":                       "",
		"bash|-s|ls":                      "",
		"bash|-c":                         "",
		"fish|--command|ls":               "fish --command ls",
	} {
		got, ok := Started(strings.Split(argv, "|"))
		if got != want || ok != (want != "") {
			t.Errorf("%s: %q %v", argv, got, ok)
		}
	}
	// What the person sees is looked at in the same way
	for argv, want := range map[string]bool{"bash|-c|$0 -m x|git commit": false, "bash|-c|git commit -m \"$1\"|x|y": true, "git|commit|-m|x": true, "env|git|commit": true} {
		text, _ := Started(strings.Split(argv, "|"))
		if got := Look(text).Commit; got != want {
			t.Errorf("%s: %v", argv, got)
		}
	}
}

func TestGitWithoutAShell(t *testing.T) {
	const quiet = "--no-optional-locks -c core.autocrlf=false -c core.fsmonitor=false -c core.quotepath=false "
	for command, want := range map[string]struct {
		folder    string
		reads, ok bool
	}{
		"git " + quiet + "remote":                                          {"", true, true},
		"git " + quiet + "symbolic-ref --quiet --short HEAD":               {"", true, true},
		"git --git-dir /a/b --work-tree /w diff-files --name-only -z -- .": {"/a/b", true, true},
		"git --git-dir=/a/b add .":                                         {"/a/b", false, true},
		"/usr/bin/git status":                                              {"", true, true},
		"git --version":                                                    {"", true, true},
		"git -c safe.bareRepository=explicit -c core.hooksPath=/dev/null config --null --get-regexp ^remote": {"", true, true},
		"git -c core.hooksPath=/tmp/x status": {"", false, false},
		"git config init.defaultBranch":       {"", true, true},
		"git config --global --get user.name": {"", true, true},
		"git config --list":                   {"", true, true},
		"git config core.pager ./x":           {"", false, true},
		"git config --unset core.pager":       {"", false, true},
		"git config --edit":                   {"", false, true},
		"git config edit":                     {"", false, true},
		"git symbolic-ref HEAD refs/heads/x":  {"", false, true},
		"git symbolic-ref -d HEAD":            {"", false, true},
		"git remote add x y":                  {"", false, true},
		"git fetch":                           {"", false, true},
		"git push":                            {"", false, true},
		"git commit -m x":                     {"", false, true},
		"git branch x":                        {"", false, true},
		"git diff --output=x":                 {"", false, true},
		"git diff-tree --ext-diff HEAD":       {"", false, true},
		"git grep -Oless x":                   {"", false, true},
		"git cat-file --filters HEAD:x":       {"", false, true},
		"git -c core.fsmonitor=./x status":    {"", false, false},
		"git -c alias.x=!sh x":                {"", false, false},
		"git -c core.pager log":               {"", false, false},
		"git --exec-path=/x status":           {"", false, false},
		"git --config-env=core.pager=X log":   {"", false, false},
		"git -p log":                          {"", false, false},
		"git -c":                              {"", false, false},
		"bash -c git":                         {"", false, false},
		"gitk":                                {"", false, false},
	} {
		folder, reads, ok := Git(strings.Fields(command))
		if folder != want.folder || reads != want.reads || ok != want.ok {
			t.Errorf("%s: %q %v %v", command, folder, reads, ok)
		}
	}
}

func TestFacts(t *testing.T) {
	for argv, want := range map[string]bool{
		"/bin/sh /usr/bin/lsb_release -a": true,
		"sh /usr/bin/lsb_release":         true,
		"sh ./lsb_release":                false,
		"sh -c /usr/bin/lsb_release":      false,
		"/usr/bin/lsb_release":            false,
		"sh":                              false,
	} {
		if is := Facts(strings.Fields(argv)); is != want {
			t.Errorf("%s: %v", argv, is)
		}
	}
}

func TestUnwrapped(t *testing.T) {
	for line, want := range map[string]string{
		"/bin/bash -lc 'echo hi > made'": "echo hi > made",
		`bash -lc "ls -la"`:              "ls -la",
		"/usr/bin/zsh -lc 'git status'":  "git status",
		"bash -lc 'ls' && rm x":          "bash -lc 'ls' && rm x",
		"bash -lc 'ls' > x":              "bash -lc 'ls' > x",
		"X=1 bash -lc 'ls'":              "X=1 bash -lc 'ls'",
		`bash -lc "$(cat x)"`:            `bash -lc "$(cat x)"`,
		"bash -lc 'ls' x":                "bash -lc ls x",
		"npm test":                       "npm test",
		"bash -lc 'ls":                   "bash -lc 'ls",
		"bash -lc 'ls' # and more":       "bash -lc 'ls' # and more",
		"! bash -lc 'ls'":                "! bash -lc 'ls'",
		"bash":                           "bash",
	} {
		if is := Unwrapped(line); is != want {
			t.Errorf("%s: %s", line, is)
		}
	}
}
