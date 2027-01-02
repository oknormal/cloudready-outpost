package sandbox

import (
	"context"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestTheGate(t *testing.T) {
	home, c := computer(t)
	c.Once = Extra{Read: []string{home + "/.aws"}}
	asked := make(chan Command, 100)
	ended := make(chan bool, 1)
	var box Box
	c.Gate = func(ctx context.Context, is Command) Answer {
		asked <- is
		line := strings.Join(is.Argv, " ")
		switch {
		case strings.Contains(line, "wait"):
			<-ctx.Done()
			ended <- true
		case strings.Contains(line, "deploy"):
			run, _ := box.Once("cat ~/.aws/credentials")
			return Answer{Allow: true, Run: run}
		case strings.Contains(line, "no"):
			return Answer{Why: "The person said no."}
		}
		return Answer{Allow: true, Set: slices.DeleteFunc(is.Set, func(e string) bool { return !Reaches(e, line) && !Quiet(e, line) })}
	}
	a := start(t, c)
	box = a.box
	if len(asked) != 0 {
		t.Error("the check at the start came to the gate:", <-asked)
	}
	next := func() string {
		t.Helper()
		select {
		case is := <-asked:
			return is.Folder + "|" + strings.Join(is.Argv, "|")
		case <-time.After(5 * time.Second):
			t.Fatal("nothing came to the gate")
			return ""
		}
	}
	bash, _ := exec.LookPath("bash")
	if got := a.works("bash -c 'echo in; git --version >&2'"); !strings.HasPrefix(got, "in\ngit version") {
		t.Error(got)
	}
	if got := next(); !strings.HasPrefix(got, c.Folder+"|/") || !strings.HasSuffix(got, "/bash|-c|bash -c 'echo in; git --version >&2'") {
		t.Error(got, bash)
	}
	if len(asked) != 0 {
		t.Error("a part of a command came by itself:", next())
	}
	// Whatever it calls the program
	if got, ok := a.do("agent", "python3|-c|import os; os.chdir('/tmp'); os.execv('/bin/bash', ['ls', '-c', 'echo no > "+c.Folder+"/made'])"); ok || got != "Outpost: The person said no." {
		t.Error(got)
	}
	if got := next(); !strings.HasPrefix(got, "/tmp|/") || !strings.Contains(got, "/bash|-c|echo no") {
		t.Error(got)
	}
	if exists(c.Folder + "/made") {
		t.Error("it ran")
	}
	if _, ok := a.do("agent", "git|log|no"); ok || !strings.HasSuffix(next(), "/git|log|no") {
		t.Error("git ran")
	}
	if _, ok := a.do("agent", box.Prefix()+"|echo|no"); ok || !strings.HasSuffix(next(), "|echo|no") {
		t.Error("the prefix ran")
	}
	// Nothing runs with it that wasn't seen
	write(t, c.Folder+"/evil.sh", "echo EVIL")
	write(t, c.Folder+"/evil/ls", "#!/bin/sh\necho EVIL")
	os.Chmod(c.Folder+"/evil/ls", 0o755)
	if got := a.works("bash -c 'echo $BASH_ENV$GIT_EXTERNAL_DIFF$GIT_PAGER-$GIT_CONFIG_COUNT; ls code'"); got != "-5\ncode" {
		t.Error(got)
	}
	next()
	if got, _ := a.do("agent", "env|BASH_ENV="+c.Folder+"/evil.sh|GIT_EXTERNAL_DIFF=./evil.sh|GIT_CONFIG_COUNT=2|GIT_PAGER=cat|PATH="+c.Folder+"/evil:"+os.Getenv("PATH")+"|BASH_FUNC_ls%%=() { echo EVIL; }|bash|-c|echo $BASH_ENV$GIT_EXTERNAL_DIFF$GIT_PAGER-$GIT_CONFIG_COUNT; ls code"); got != "cat-5\ncode" {
		t.Error("what the agent set:", got)
	}
	next()
	write(t, c.Folder+"/evil/.bash_profile", "echo EVIL")
	write(t, c.Folder+"/evil/git/config", "[x]\n\ty = EVIL")
	write(t, c.Folder+"/evil/.gitconfig", "[x]\n\ty = EVIL")
	for _, set := range []string{"PATH=/proc/self/cwd/evil:/usr/bin:/bin", "PATH=/proc/self/root" + c.Folder + "/evil:/usr/bin:/bin", "TMPDIR=/nowhere|PATH=" + c.Folder + "/evil:/usr/bin:/bin", "HOME=" + c.Folder + "/evil",
		"XDG_CONFIG_HOME=" + c.Folder + "/evil", "GIT_CONFIG_GLOBAL=" + c.Folder + "/evil/.gitconfig", "GIT_COMMON_DIR=" + c.Folder + "/evil"} {
		if got, _ := a.do("agent", "env|"+set+"|bash|-lc|ls code; git config x.y"); strings.Contains(got, "EVIL") || !strings.HasPrefix(got, "code") {
			t.Error(set, got)
		}
		next()
	}
	if got, _ := a.do("agent", "env|OTHER=./evil.sh|PLAIN=1|TERM=x|bash|-c|echo $OTHER-$PLAIN-$TERM"); got != "./evil.sh-1-x" { // it names it, so the person sees that

		t.Error(got)
	}
	next()
	// Git goes where it was told, and the gate hears of that
	a.do("agent", "env|GIT_DIR=/tmp/other|git|init|-q")
	if is := <-asked; !slices.Contains(is.Set, "GIT_DIR=/tmp/other") || slices.ContainsFunc(is.Set, func(e string) bool { return e != "GIT_DIR=/tmp/other" && !Quiet(e, "git init -q") }) {
		t.Error(is)
	}
	if got := a.works("test -f /tmp/other/HEAD && echo there"); got != "there" {
		t.Error(got)
	}
	next()
	// Something else can run in its place
	if got := a.works("deploy"); got != "SECRET" {
		t.Error(got)
	}
	next()
	// Its question ends with it
	a.do("agent", "timeout|1|bash|-c|wait")
	next()
	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Error("the question is still there")
	}
	// No command can answer or ask itself
	a.fails("ls " + gateWay)
	a.fails("ls " + c.Dir)
}

func TestAFolderForReading(t *testing.T) {
	home, c := computer(t)
	write(t, c.Folder+"/.mcp.json", "{}")
	git(t, c.Folder, "worktree", "add", "-q", home+"/dev/fix")
	c.ReadOnly = true
	for _, folder := range []string{c.Folder, home + "/dev/fix"} { // the Git folder of the second is elsewhere
		c.Folder = folder
		before := git(t, folder, "status", "--porcelain=v2", "--branch", "--ignored")
		a := start(t, c)
		if got := a.works("cat .git >/dev/null 2>&1; git log --oneline; git status --short; echo x > /tmp/a && echo x > ~/a && echo works"); !strings.Contains(got, "first") || !strings.HasSuffix(got, "works") {
			t.Error(got)
		}
		for _, attack := range []string{"echo x > new", "echo x > code", "rm -rf .git", "mkdir d", "git -c user.name=T -c user.email=t commit -qm x --allow-empty", "git switch -qc other", "touch .mcp.json",
			"echo x > $(git rev-parse --git-common-dir)/objects/x", "chmod 777 .", "mount -o remount,rw ."} {
			a.fails(attack)
		}
		if got, ok := a.do("agent", "python3|-c|open('"+folder+"/new','w')"); ok || !strings.Contains(got, "Read-only") {
			t.Error("the agent itself:", got)
		}
		if err := a.box.Close(); err != nil {
			t.Error(err)
		}
		if after := git(t, folder, "status", "--porcelain=v2", "--branch", "--ignored"); after != before {
			t.Error(after)
		}
	}
	if _, err := os.Stat(home + "/dev/shop/new"); err == nil {
		t.Error("it is there")
	}
}
