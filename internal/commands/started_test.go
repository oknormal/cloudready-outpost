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
