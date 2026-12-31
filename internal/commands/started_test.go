package commands

import (
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestStarted(t *testing.T) {
	defer func(was bool) { onWindows = was }(onWindows)
	onWindows = true
	for argv, want := range map[string]string{
		"/usr/bin/bash|-c|npm test && ls":       "npm test && ls",
		"bash|-lc|ls":                           "ls",
		"zsh|-l|-i|-c|ls":                       "ls",
		"bash|-o|pipefail|-ec|ls":               "ls",
		"bash|-eo|pipefail|-c|ls":               "ls",
		"bash|--norc|--noprofile|-c|ls":         "ls",
		"bash|-c|$0|rm":                         "bash -c '$0' rm",
		"bash|--rcfile|x|-c|ls":                 "bash --rcfile x -c ls",
		"bash|--init-file=x|-c|ls":              "bash '--init-file=x' -c ls",
		"/bin/sh|deploy.sh|now":                 "sh deploy.sh now",
		"bash|-x|a b":                           "bash -x 'a b'",
		"/usr/bin/git|commit|-m|it's":           `git commit -m "it's"`,
		"bash":                                  "",
		"bash|-i":                               "",
		"bash|-l|-":                             "",
		"bash|-s|ls":                            "",
		"bash|-c":                               "",
		"fish|--command|ls":                     "fish --command ls",
		"pwsh|-NoProfile|-Command|npm test; ls": "npm test; ls",
		`C:\Program Files\PowerShell\7\pwsh.exe|-c|npm|test`: "npm test",
		"powershell|-ExecutionPolicy|Bypass|-Command|ls":     "ls",
		"powershell|-NoProfile|-EncodedCommand|bABzACAALgA=": "ls .",
		"powershell|-enc|bABzACAALgA=|x":                     "",
		"powershell|-File|a.ps1|now":                         "powershell -File a.ps1 now",
		"pwsh|deploy.ps1":                                    "pwsh deploy.ps1",
		"pwsh|-NoExit|-Command|ls":                           "",
		"pwsh|-Command|-":                                    "",
		"pwsh|-NoLogo|-NonInteractive":                       "",
		"pwsh":                                               "",
		"cmd|/c|npm test":                                    "npm test",
		"cmd":                                                "",
		"cmd|/k|ls":                                          "",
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

func TestPrompt(t *testing.T) {
	for line, want := range map[string]string{
		`/d /s /c "npm test"`:               `npm test`,
		`/d /s /c "npm run "a b""`:          `npm run "a b"`,
		`/c npm test "a b"`:                 `npm test "a b"`,
		`/C dir`:                            `dir`,
		`/cdir`:                             `dir`,
		`/v:on /e:on/c dir`:                 `dir`,
		`/c "C:\Program Files\x\x.exe" now`: `"C:\Program Files\x\x.exe" now`,
		`/c ""C:\Program Files\x\x.exe" "now then""`: `"C:\Program Files\x\x.exe" "now then"`,
		`/s /c "C:\Program Files\x\x.exe" now`:       `C:\Program Files\x\x.exe now`,
		`/c "npm test"`:                              `npm test`,
		`/c "dir & git push"`:                        `dir & git push`,
		`/k dir`:                                     "",
		``:                                           "",
		`/c`:                                         "",
		`/q`:                                         "",
		`dir`:                                        "",
	} {
		if got, ok := Prompt(line); ok != (want != "") || ok && got != want {
			t.Errorf("%s: %q %v", line, got, ok)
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
		"git -C /a -C b status":                                            {"/a/b ", true, true},
		"git -C /a --git-dir .git status":                                  {"/a .git", true, true},
		"git --version":                                                    {"", true, true},
		"git -C ../a status":                                               {"../a ", true, true},
		"git -C link/.. status":                                            {"", false, false},
		"git -C link -C .. status":                                         {"", false, false},
		"git --git-dir=link/../.git status":                                {"", false, false},
		"git stash list --output=x":                                        {"", false, true},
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
		in, folder, reads, ok := Git(strings.Fields(command))
		folder = strings.TrimPrefix(in+" "+folder, " ")
		if filepath.ToSlash(folder) != want.folder || reads != want.reads || ok != want.ok {
			t.Errorf("%s: %q %v %v", command, folder, reads, ok)
		}
	}
}

func TestIn(t *testing.T) {
	cases := [][3]string{{"/a", "b", "/a/b"}, {"/a", "", "/a"}, {"/a", "../b", "/b"}, {"/a", "/b/../c", "/c"}}
	if runtime.GOOS == "windows" {
		cases = [][3]string{{`C:\a`, "b", `C:\a\b`}, {`C:\a`, "/b", `C:\b`}, {`C:\a`, `\b`, `C:\b`}, {`C:\a`, "D:b", `D:\b`}, {`C:\a`, "C:b", `C:\a\b`}, {`C:\a`, "D:/b", `D:\b`}, {`C:\a`, "", `C:\a`}}
	}
	for _, c := range cases {
		if got := In(c[0], c[1]); got != c[2] {
			t.Error(c, got)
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
