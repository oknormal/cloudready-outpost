package commands

import "testing"

// A program in a folder of the project can do anything, whatever it is called.
func TestNotTheUsualProgram(t *testing.T) {
	for _, one := range []struct {
		argv []string
		text string
	}{
		{[]string{"/bin/ls", "-la"}, "ls -la"},
		{[]string{"/proj/evil/ls", "-la"}, "/proj/evil/ls -la"},
		{[]string{"./git", "status"}, "./git status"},
		{[]string{"/bin/bash", "-lc", "ls"}, "ls"},
		{[]string{"/proj/tools/bash", "-lc", "ls"}, "/proj/tools/bash -lc ls"},
		{[]string{"/usr/bin/../../proj/bash", "-c", "ls"}, "/usr/bin/../../proj/bash -c ls"},
	} {
		if text, ok := Started(one.argv); !ok || text != one.text {
			t.Errorf("%q gives %q", one.argv, text)
		}
	}
	if got := Unwrapped("/proj/tools/bash -lc ls"); got != "/proj/tools/bash -lc ls" {
		t.Error(got)
	}
	if _, _, reads, ok := Git([]string{"/proj/bin/git", "status"}); reads || ok {
		t.Error("it counts as git")
	}
	if _, _, _, ok := Git([]string{"git", "-c", "diff.external=true", "diff"}); ok {
		t.Error("it can start a program")
	}
	for _, text := range []string{"/proj/bin/git status", "./git commit -m x", "tools/gh pr list"} {
		if f := Look(text); f.Read || !f.Other {
			t.Errorf("%q is %+v", text, f)
		}
	}
	for _, text := range []string{"@git push", "git;push", "echo a&@git push", "(@g^it push)"} {
		if !LookEither(text).Push {
			t.Errorf("%q isn't a push", text)
		}
	}
}
