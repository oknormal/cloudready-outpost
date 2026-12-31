package sandbox

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestTheGateOnWindows(t *testing.T) {
	if os.Getenv("OUTPOST_TEST_ADDED") == "" { // see agents.Tried
		t.Skip("it hangs on Windows 11, and the agents that need the gate are off there. OUTPOST_TEST_ADDED=1 tries it")
	}
	_, c := computer(t)
	asked, ended := make(chan Command, 100), make(chan bool, 10)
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
		return Answer{Allow: true}
	}
	a := start(t, c)
	box = a.Box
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
	for _, one := range []struct {
		argv []string
		gets string
		says string
	}{
		{[]string{"bash", "-c", "echo in; git --version"}, "bash|-c|echo in; git --version", "in\ngit version"},
		{[]string{"git", "log", "--oneline"}, "git|log|--oneline", ""},
		{[]string{"cmd", "/c", "echo", "a b"}, `cmd|/c|echo "a b"`, `"a b"`},
		{[]string{"pwsh", "-NoProfile", "-Command", "Write-Output 'x  y'"}, "pwsh|-NoProfile|-Command|Write-Output 'x  y'", "x  y"},
	} {
		if one.argv[0] == "pwsh" && shells()["pwsh"] == "" {
			continue
		}
		got := a.works(one.argv...)
		if !strings.Contains(strings.ReplaceAll(got, "\r", ""), one.says) {
			t.Errorf("%q gave %q", one.argv, got)
		}
		if got := next(); got != c.Folder+"|"+one.gets {
			t.Errorf("%q came as %q", one.argv, got)
		}
		if len(asked) != 0 {
			t.Error("a part of a command came by itself:", next())
		}
	}
	made := filepath.Join(c.Folder, "made")
	for _, argv := range [][]string{{"bash", "-c", "echo no > made"}, {"cmd", "/c", "echo no > made"}, {"powershell", "-Command", "echo no > made"}, {"git", "log", "no"}} {
		got, ok := a.do(argv...)
		if ok || !strings.HasPrefix(got, "Outpost: The person said no.") || !strings.Contains(got, "126") {
			t.Errorf("%q gave %q", argv, got)
		}
		next()
	}
	if exists(made) {
		t.Error("it ran")
	}
	// The real ones, wherever they are, and what starts any program in the box of the commands
	root := os.Getenv("SystemRoot")
	for _, p := range append(ofWindows(), filepath.Join(root, `System32\WindowsPowerShell\v1.0\powershell.exe`), filepath.Join(root, `SysWOW64\WindowsPowerShell\v1.0\powershell.exe`)) {
		if filepath.Ext(p) != ".exe" || !exists(p) {
			continue
		}
		if out, ok := a.do(p, "/?"); ok {
			t.Errorf("%s started: %s", p, out)
		}
	}
	a.fails(box.Prefix(), "echo hi")
	if len(asked) != 0 {
		t.Error("this came to the gate:", next())
	}
	// Something else can run in its place
	if got := a.works("bash", "-c", "deploy"); got != "SECRET" {
		t.Error(got)
	}
	next()
	// Its question ends with it
	a.do("kill", "bash", "-c", "wait")
	next()
	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Error("the question is still there")
	}
	// No command can answer or ask itself, or change what the agent has of its own
	a.fails("bash", "-c", "ls '"+filepath.ToSlash(c.Dir)+"/shell'")
	for len(asked) > 0 {
		<-asked
	}
	data := filepath.Join(c.Dir, "data", "Roaming")
	a.works("write", filepath.Join(data, "settings"))
	a.fails("bash", "-c", "cat '"+filepath.ToSlash(data)+"/settings'")
	a.fails("bash", "-c", "echo x > '"+filepath.ToSlash(data)+"/settings'")
}

func TestAFolderForReadingOnWindows(t *testing.T) {
	home, c := computer(t)
	fix := filepath.Join(home, "dev", "fix")
	git := func(folder string, args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir, cmd.Env = folder, append(os.Environ(), "HOME="+home)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatal(string(out))
		}
		return string(out)
	}
	write(t, filepath.Join(c.Folder, ".mcp.json"), "{}")
	git(c.Folder, "worktree", "add", "-q", fix)
	c.ReadOnly = true
	for _, folder := range []string{c.Folder, fix} { // the Git folder of the second is elsewhere
		c.Folder = folder
		before := git(folder, "status", "--porcelain=v2", "--branch", "--ignored")
		a := start(t, c)
		if got := a.works("bash", "-c", "git log --oneline; echo x > /tmp/a && echo x > ~/a && echo works"); !strings.Contains(got, " x") || !strings.HasSuffix(got, "works") {
			t.Error(got)
		}
		for _, attack := range []string{"echo x > new", "echo x > code", "rm -rf .git", "mkdir d", "git -c user.name=T -c user.email=t commit -qm x --allow-empty", "git switch -qc other", "echo x >> .mcp.json",
			"echo x > $(git rev-parse --git-common-dir)/objects/x"} {
			a.fails("bash", "-c", attack)
		}
		a.fails("write", filepath.Join(folder, "new"))
		if err := a.Close(); err != nil {
			t.Error(err)
		}
		if after := git(folder, "status", "--porcelain=v2", "--branch", "--ignored"); after != before {
			t.Error(after)
		}
	}
}

// The tools of an agent are at a pipe that only the person can open. In its box there is another one.
func TestOnlyTheAgentReachesItsTools(t *testing.T) {
	_, c := computer(t)
	box, err := New(c)
	if err != nil {
		t.Fatal(err)
	}
	l, err := ListenPipe()
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	go func() {
		for {
			tool, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer tool.Close()
				line, _ := bufio.NewReader(tool).ReadString('\n')
				fmt.Fprintf(tool, "you said %s", line)
			}()
		}
	}()
	file := write(t, filepath.Join(c.Dir, "agent", "outpost"), l.Addr().String())
	a := began(t, box)
	for range 3 {
		if got := a.works("pipe", file); got != "you said hi" {
			t.Error(got)
		}
	}
	name, _ := os.ReadFile(file)
	if string(name) == l.Addr().String() {
		t.Error("the box has the one of the person")
	}
	a.fails("bash", "-c", "cat '"+filepath.ToSlash(file)+"'")
	for _, name := range []string{string(name), l.Addr().String()} {
		a.fails("bash", "-c", "echo hi > '"+strings.ReplaceAll(name, `\`, "/")+"'")
		if got, _ := a.do("powershell", "-NoProfile", "-Command", "[IO.File]::Open('"+name+"', 'Open', 'ReadWrite'); 'end'"); strings.Contains(got, "CanRead") || !strings.Contains(got, "denied") {
			t.Error("a command:", got)
		}
	}
}

// Other logins of the person: folders, and what Windows keeps for programs.
func TestNoOtherLogins(t *testing.T) {
	home, c := computer(t)
	hidden := filepath.Join(home, ".agent", "ipc")
	write(t, filepath.Join(hidden, "way"), "SECRET")
	c.AgentHidden = []string{hidden}
	name := fmt.Sprintf("outpost-test-%d", time.Now().UnixNano())
	cmdkey := filepath.Join(os.Getenv("SystemRoot"), `System32\cmdkey.exe`)
	if out, err := exec.Command(cmdkey, "/generic:"+name, "/user:someone", "/pass:SECRET").CombinedOutput(); err != nil {
		t.Skip("Windows keeps nothing for this user:", string(out))
	}
	defer exec.Command(cmdkey, "/delete:"+name).Run()
	if out, _ := exec.Command(cmdkey, "/list").CombinedOutput(); !strings.Contains(string(out), name) {
		t.Fatal("the test doesn't see it:", string(out))
	}
	a := start(t, c)
	a.fails("read", filepath.Join(hidden, "way"))
	if got, _ := a.do(cmdkey, "/list"); strings.Contains(got, name) {
		t.Error("the agent sees it:", got)
	}
	if got, _ := a.do("bash", "-c", "cmdkey //list; cmdkey /list"); strings.Contains(got, name) {
		t.Error("a command sees it:", got)
	}
}

// What was looked at is what runs, whatever a program makes of the line that the agent wrote. This needs no sandbox.
func TestWhatRunsAfterTheGate(t *testing.T) {
	l, err := ListenPipe()
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	asked := []Command{}
	go gate{func(ctx context.Context, is Command) Answer {
		asked = append(asked, is)
		switch text := strings.Join(is.Argv, " "); {
		case strings.Contains(text, "wait"):
			<-ctx.Done()
			return Answer{Allow: true}
		case strings.Contains(text, "other"):
			return Answer{Allow: true, Run: "echo instead"}
		case strings.Contains(text, "no"):
			return Answer{Why: "No."}
		}
		return Answer{Allow: true}
	}}.Serve(l)
	o := &outside{plan: plan{Shells: map[string]string{"bash": `C:\a b\bash.exe`, "git": `C:\git.exe`, "cmd": `C:\cmd.exe`}}, shell: "bash"}
	o.Gate = l.Addr().String()
	for _, one := range []struct {
		is              request
		gets, runs, err string
	}{
		{request{Name: "bash", Args: []string{"-c", `echo "a"`}, Tail: `-c "echo \"a\""`}, `bash|-c|echo "a"`, `"C:\a b\bash.exe" -c "echo \"a\""`, ""},
		{request{Name: "git", Args: []string{"log"}, Tail: "log", Env: []string{`Git_Dir=C:\x`}}, `Git_Dir=C:\x: git|log`, `C:\git.exe log`, ""},
		{request{Name: "cmd", Args: []string{"/d", "/c", "echo", "a"}, Tail: "/d /c echo a"}, "cmd|/c|echo a", `C:\cmd.exe /d /v:off /s /c "echo a"`, ""},
		{request{Name: "cmd", Tail: "/k echo a"}, "cmd", `C:\cmd.exe /k echo a`, ""},
		{request{Name: "bash", Args: []string{"-c", "echo no"}}, "bash|-c|echo no", "", "No."},
		{request{Name: "bash", Args: []string{"-c", "other"}}, "bash|-c|other", `"C:\a b\bash.exe" -c "echo instead"`, ""},
		{request{Name: "pwsh", Args: []string{"-c", "ls"}}, "", "", "pwsh doesn't work in the sandbox"},
		{request{Name: prefixName, Args: []string{"ls"}}, "", "", "start a shell"},
	} {
		asked = nil
		_, line, err := o.gated(&one.is, make(chan struct{}))
		got := ""
		for _, a := range asked {
			if len(a.Set) > 0 {
				got = strings.Join(a.Set, " ") + ": "
			}
			got += strings.Join(a.Argv, "|")
		}
		if got != one.gets || line != one.runs || (err == nil) != (one.err == "") || err != nil && !strings.Contains(err.Error(), one.err) {
			t.Errorf("%v: asked %q, runs %q, %v", one.is, got, line, err)
		}
	}
	gone := make(chan struct{})
	time.AfterFunc(100*time.Millisecond, func() { close(gone) })
	if _, _, err := o.gated(&request{Name: "bash", Args: []string{"-c", "wait"}}, gone); err == nil {
		t.Error("it would run after the agent stopped it")
	}
}

func TestThePipeOfTheToolsChanges(t *testing.T) {
	l, err := ListenPipe()
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			line, _ := bufio.NewReader(c).ReadString('\n')
			fmt.Fprintf(c, "you said %s", line)
			c.Close()
		}
	}()
	o := &outside{dir: t.TempDir()}
	tools := write(t, filepath.Join(o.dir, "agent", "tools"), l.Addr().String())
	other := write(t, filepath.Join(o.dir, "agent", "other"), "text")
	if err := o.toTools(""); err != nil {
		t.Fatal(err)
	}
	name, _ := os.ReadFile(tools)
	if text, _ := os.ReadFile(other); string(text) != "text" || string(name) == l.Addr().String() || !strings.HasPrefix(string(name), pipeName) {
		t.Fatalf("%q %q", text, name)
	}
	for range 2 {
		c, err := DialPipe(string(name))
		if err != nil {
			t.Fatal(err)
		}
		fmt.Fprintln(c, "hi")
		if got, _ := bufio.NewReader(c).ReadString('\n'); got != "you said hi\n" {
			t.Errorf("%q", got)
		}
		c.Close()
	}
}
