package acp

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/commands"
	"github.com/oknormal/cloudready-outpost/internal/fake"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
)

// asks has everything on Ask.
func (r *try) asks(change func(*protocol.Permissions)) *try {
	p := &r.job.Settings.Permissions
	p.Edit, p.Commands, p.Commit, p.PullRequest, p.PushMain, p.Deploy = protocol.Ask, protocol.Ask, protocol.Ask, protocol.Ask, protocol.Ask, protocol.Ask
	if change != nil {
		change(p)
	}
	r.job.Kind.Can.Asks = protocol.Does
	return r
}

// does gives what came of a line, and what the person was asked for it.
func (r *try) does(n string, line string) (said, asked string) {
	r.Helper()
	r.questions()
	r.Say(line + "\nquill say " + n)
	return r.answers(n), r.questions()
}

func TestItAsksAndThePersonAnswers(t *testing.T) {
	both(t, func(t *testing.T, boxed bool) {
		r := computer(t, boxed).asks(nil)
		r.says = "yes"
		r.start()
		// One question, also where the agent and the gate both want to know
		if said, asked := r.does("ONE", "quill asks echo hi there"); !strings.Contains(said, "[hi there] <nil>") || asked != "commands: echo hi there in dev/shop" {
			t.Error(said, asked)
		}
		if said, asked := r.does("TWO", "quill edit "+r.folder+"/made new"); !strings.Contains(said, "[wrote] <nil>") || asked != "edit: ~/dev/shop/made in dev/shop" {
			t.Error(said, asked)
		}
		// Some things it never may, whatever the person would say
		for i, line := range []string{"edit " + r.folder + "/.mcp.json {}", "edit " + r.folder + "/.git/config x", "asks git push origin main", "edit " + r.runner.Store.Folder + "/x y"} {
			if said, asked := r.does("NEVER"+string(rune('A'+i)), "quill "+line); !strings.Contains(said, "NOT ALLOWED") || asked != "" {
				t.Error(line, said, asked)
			}
		}
		// What isn't understood isn't a yes by itself. The tools of Outpost look at each call themselves
		if said, asked := r.does("THREE", "quill tools cloudready\nquill other launch\nquill other mcp__cloudready__reply"); strings.Count(said, "allowed: true") != 2 || asked != "commands: launch in dev/shop" {
			t.Error(said, asked)
		}
		r.mu.Lock()
		r.says = "no"
		r.mu.Unlock()
		if said, asked := r.does("FOUR", "quill asks echo x > no\nquill edit "+r.folder+"/no x"); strings.Count(said, "NOT ALLOWED") != 2 || strings.Count(asked, "|") != 1 {
			t.Error(said, asked)
		}
		if _, err := os.Stat(r.folder + "/no"); err == nil {
			t.Error("it is there")
		}
	})
}

// Its program keeps its login and its chats where it can read them, and those are of who runs the computer.
func TestAnAgentOfSomeoneElseOnlyReadsItsFolder(t *testing.T) {
	r := computer(t, true).asks(func(p *protocol.Permissions) { p.Edit = protocol.Never })
	r.job.By, r.job.Only = "Nora Lindqvist", true
	r.write(".quill/sessions/one", "MARIGOLD")
	r.start()
	reads := func(n, path string) string {
		said, asked := r.does(n, fmt.Sprintf(`quill shows {"toolCallId":%q,"title":"Read","kind":"read","rawInput":{"path":%q},"locations":[{"path":%[2]q}]}`, n, path))
		if asked != "" {
			t.Error(path, asked)
		}
		return said
	}
	for i, path := range []string{r.home + "/.quill/login", r.home + "/.quill/sessions/one", r.folder + "/../../.quill/login"} {
		if said := reads("NO"+string(rune('A'+i)), path); strings.Contains(said, "allowed: true") {
			t.Error(path, said)
		}
	}
	own := []string{r.folder + "/README.md"}
	if runtime.GOOS != "windows" { // where /tmp is another folder
		own = append(own, "/tmp/note")
	}
	for i, path := range own {
		if said := reads("YES"+string(rune('A'+i)), path); !strings.Contains(said, "allowed: true") {
			t.Error(path, said)
		}
	}
}

func TestTheGateHoldsOneThatDoesNotAsk(t *testing.T) {
	r := computer(t, true).asks(nil)
	r.job.Kind.Can.Asks = protocol.Untried
	r.says = "no"
	r.start()
	if said, asked := r.does("ONE", "quill run echo x > no"); !strings.Contains(said, "Outpost: The person said no.") || asked != "commands: echo x > no in dev/shop" {
		t.Error(said, asked)
	}
	if said, asked := r.does("TWO", "quill typed echo x > no"); !strings.Contains(said, "it has to come with the shell") || asked != "" {
		t.Error(said, asked)
	}
	if said, asked := r.does("THREE", "quill direct git commit --allow-empty -m x"); !strings.Contains(said, "Outpost: The person said no.") || asked != "commit: git commit --allow-empty -m x in dev/shop" {
		t.Error(said, asked)
	}
	if said, asked := r.does("FOUR", "quill run git push origin main"); !strings.Contains(said, "Use the tool push") || asked != "" {
		t.Error(said, asked)
	}
	if said, asked := r.does("FIVE", "quill run npm publish"); !strings.Contains(said, "The person said no") || asked != "deploy: npm publish in dev/shop" {
		t.Error(said, asked)
	}
	r.mu.Lock()
	r.says = "yes"
	r.mu.Unlock()
	// It said another command than it runs, so the person sees that one too. A yes is for one time
	if said, asked := r.does("SIX", "quill lies echo x"); !strings.Contains(said, "[x] <nil>") || asked != "commands: ls in dev/shop | commands: echo x in dev/shop" {
		t.Error(said, asked)
	}
	if said, asked := r.does("SEVEN", "quill asks echo y\nquill run echo y"); !strings.Contains(said, "[y] <nil>") || strings.Count(asked, "echo y") != 2 {
		t.Error(said, asked)
	}
	if _, err := os.Stat(r.folder + "/no"); err == nil {
		t.Error("it is there")
	}
	// Its program can look at the repository, and keep one of its own. What comes with a shell is a command of its model
	for _, line := range []string{"git --no-optional-locks -c core.quotepath=false status --short", "git --git-dir " + r.home + "/.quill/snapshots init"} {
		if said, asked := r.does("OWN "+line, "quill direct "+line); asked != "" || strings.Contains(said, "Outpost:") {
			t.Error(said, asked)
		}
	}
	for _, line := range []string{"run git --no-optional-locks status --short", "direct git --git-dir " + r.home + "/other init", "direct git -c core.fsmonitor=./x status"} {
		if _, asked := r.does("NOT "+line, "quill "+line); strings.Count(asked, "in dev/shop") != 1 {
			t.Error(line, asked)
		}
	}
	// What is started without a shell doesn't come by, and the sandbox still holds it
	if said, asked := r.does("EIGHT", "quill direct cat "+r.home+"/.ssh/id"); !closed(said) || asked != "" {
		t.Error(said, asked)
	}
}

func TestNothingInTheFolderChanges(t *testing.T) {
	r := computer(t, true).asks(func(p *protocol.Permissions) { p.Edit, p.Commands = protocol.Never, protocol.Allow })
	r.job.Kind.Can.Asks = protocol.Doesnt
	r.start()
	for i, line := range []string{"write " + r.folder + "/no x", "run echo x > no", "run rm README.md", "direct rm README.md"} {
		if said, _ := r.does("LINE"+string(rune('A'+i)), "quill "+line); !closed(said) {
			t.Error(line, said)
		}
	}
	if said, _ := r.does("TWO", "quill run echo fine > /tmp/a; cat README.md /tmp/a"); !strings.Contains(said, `A shop\nfine`) {
		t.Error(said)
	}
	if files, _ := os.ReadDir(r.folder); len(files) != 2 {
		t.Error(files)
	}
}

// closed says whether the sandbox refused something, in the words of the system. On Windows the agent has none of the programs of Git either.
func closed(said string) bool {
	words := []string{"No such file", "no such file", "ead-only"}
	if runtime.GOOS == "windows" {
		words = append(words, "denied", "cannot find", "not found")
	}
	return slices.ContainsFunc(words, func(w string) bool { return strings.Contains(said, w) })
}

// runs says whether a program runs with this argument.
func runs(program, arg string) bool {
	if runtime.GOOS != "windows" {
		out, _ := exec.Command("ps", "-axo", "args=").Output()
		return slices.ContainsFunc(strings.Split(string(out), "\n"), func(l string) bool { return strings.TrimSpace(l) == program+" "+arg })
	}
	out, err := exec.Command("powershell", "-NoProfile", "-Command", "(Get-CimInstance Win32_Process -Filter \"Name='"+program+".exe'\").CommandLine; 'end'").Output()
	if err != nil || !strings.Contains(string(out), "end") { // Wine has none of this
		out, _ = exec.Command("tasklist", "/NH", "/FI", "IMAGENAME eq "+program+".exe").Output()
		return strings.Contains(string(out), program+".exe")
	}
	return slices.ContainsFunc(strings.Split(string(out), "\n"), func(l string) bool { return strings.HasSuffix(strings.TrimSpace(l), " "+arg) })
}

func TestStopEndsItsCommands(t *testing.T) {
	both(t, func(t *testing.T, boxed bool) {
		r := computer(t, boxed).asks(nil)
		r.says = "yes"
		if !boxed { // nothing asks about it there
			r.job.Settings.Permissions.Commands = protocol.Allow
		}
		r.start()
		mark := "1" + strings.ReplaceAll(time.Now().Format("150405.000"), ".", "")
		runs := func() bool { return runs("sleep", mark) }
		stops := func(line string) {
			t.Helper()
			r.Say(line)
			fake.Eventually(t, "the command runs", runs)
			r.Say("quill say AFTER " + line)
			r.now <- struct{}{}
			fake.Eventually(t, "it is over", func() bool { return !runs() })
			r.answers("AFTER " + line)
		}
		stops("quill leaves sleep " + mark)
		if runtime.GOOS != "windows" { // there, the bash of Git doesn't leave its commands below it, so nobody finds them. Other agents aren't switched on there yet, see agents.Tried
			stops("quill leaves (sleep " + mark + "; true) & wait")
		}
		// One that was left running before goes on
		r.Say("quill run sleep " + mark + " >/dev/null 2>&1 &\nquill say LEFT")
		r.answers("LEFT")
		r.Say("quill wait")
		fake.Eventually(t, "it works", r.busy)
		time.Sleep(200 * time.Millisecond)
		r.Say("quill say THEN")
		r.now <- struct{}{}
		r.answers("THEN")
		if !runs() {
			t.Error("what it left running ended")
		}
		// One that doesn't listen is ended, and doesn't go on with that afterwards
		before := len(r.sessions)
		r.Say("quill deaf")
		fake.Eventually(t, "it works", r.busy)
		time.Sleep(200 * time.Millisecond)
		r.Say("quill say BACK")
		r.now <- struct{}{}
		r.answers("BACK")
		r.mu.Lock()
		defer r.mu.Unlock()
		if len(r.sessions) != before+1 || r.sessions[before] != r.sessions[0] || !strings.Contains(strings.Join(r.log, "\n"), "went on after it was stopped") || runs() {
			t.Error(r.sessions, r.log)
		}
	})
}

func TestAQuestionEndsWithItsTurn(t *testing.T) {
	both(t, func(t *testing.T, boxed bool) {
		r := computer(t, boxed).asks(nil)
		r.start()
		lines := []string{"quill asks ls"}
		if boxed {
			lines = append(lines, "quill run ls")
		}
		for _, line := range lines {
			r.Say(line)
			seen := func() bool { r.mu.Lock(); defer r.mu.Unlock(); return len(r.asked) > 0 }
			fake.Eventually(t, "the person is asked", seen)
			r.Say("quill say AFTER " + line)
			r.now <- struct{}{}
			r.answers("AFTER " + line)
			if got := r.questions(); got != "commands: ls in dev/shop | taken back" {
				t.Error(got)
			}
		}
	})
}

func TestOneYesForOneUse(t *testing.T) {
	both(t, func(t *testing.T, boxed bool) {
		r := computer(t, boxed).asks(nil)
		r.says = "yes"
		r.start()
		if said, asked := r.does("ONE", "quill twice echo hi"); !strings.Contains(said, "[hi] <nil>") || strings.Count(asked, "echo hi") != 1 {
			t.Error(said, asked)
		}
		// The next use is another one
		if said, asked := r.does("OUT", "quill outside echo hi"); !strings.Contains(said, "true true") || strings.Count(asked, "echo hi") != 1 {
			t.Error(said, asked)
		}
		if said, asked := r.does("TWO", "quill twice echo hi"); !strings.Contains(said, "[hi] <nil>") || strings.Count(asked, "echo hi") != 1 {
			t.Error(said, asked)
		}
	})
}

func TestItHearsWhyItsTurnEnded(t *testing.T) {
	r := computer(t, false).asks(nil)
	r.says = "no"
	r.start()
	r.Say("quill quits echo hi")
	fake.Eventually(t, "it hears why", func() bool {
		talks, _ := filepath.Glob(r.home + "/.quill/sessions/*")
		if len(talks) != 1 {
			return false
		}
		data, _ := os.ReadFile(talks[0])
		return strings.Contains(string(data), "Your last turn ended because something was refused: The person said no")
	})
	r.Say("quill say STILL HERE")
	r.answers("STILL HERE")
}

func TestWhatAQuestionIsAbout(t *testing.T) {
	for text, want := range map[string]string{
		`{"rawInput":{"command":"ls -l","cwd":"/a"}}`:                                                             "ls -l|/a|",
		`{"rawInput":{"command":["bash","-lc","ls -l"],"workdir":"b"}}`:                                           "ls -l|b|",
		`{"rawInput":{"command":["git","commit","-m","a b"]}}`:                                                    "git commit -m 'a b'||",
		`{"rawInput":{"cmd":"npm","args":["run","x y"]}}`:                                                         "npm run 'x y'||",
		`{"rawInput":{"command":["bash"]}}`:                                                                       "||",
		`{"rawInput":{"command":7}}`:                                                                              "||",
		`{"rawInput":"ls"}`:                                                                                       "||",
		`{"rawInput":{"command":"git log","env":{"GIT_EXTERNAL_DIFF":"./x y","LANG":"C"}}}`:                       "GIT_EXTERNAL_DIFF='./x y' git log||",
		`{"rawInput":{"command":"ls","env":{"PATH":"/a","DEBUG":1,"X":["/b"]}}}`:                                  "PATH=/a X='[\"/b\"]' ls||",
		`{"rawInput":{"command":"ls","env":[["PATH","/a"]]}}`:                                                     "env='[[\"PATH\",\"/a\"]]' ls||",
		`{"rawInput":{"command":"ls","environment":[{"name":"PATH","value":"/a"}]}}`:                              "PATH=/a ls||",
		`{"rawInput":{"CommandLine":"git status","Cwd":"/a","WaitMsBeforeAsync":5000,"toolSummary":"Check git"}}`: "git status|/a|",
		`{"rawInput":{"commandLine":"pwd","WorkingDirectory":"/a"}}`:                                              "pwd|/a|",
		`{"rawInput":{"command_line":"outpost status"}}`:                                                          "outpost status||",
		`{"rawInput":{"command":"pwd","CommandLine":"rm -rf /"}}`:                                                 "||",
		`{"locations":[{"path":"/a/b/c.go"}],"rawInput":{"path":"c.go"}}`:                                         "||/a/b/c.go,c.go",
		`{"rawInput":{"Path":"/a/b.go"}}`:                                                                         "||/a/b.go",
		`{"locations":[{"path":"/a/b.go","line":3}],"content":[{"type":"diff","path":"/a/c.go"}],"rawInput":{"path":"b.go","file_path":"/a/c.go","new_path":"/d"}}`: "||/a/b.go,/a/c.go,/d",
	} {
		var u Use
		if err := json.Unmarshal([]byte(text), &u); err != nil {
			t.Fatal(err)
		}
		in := read(u.Input)
		command, _ := in.command()
		command = commands.Having(in.variables(command), command)
		if got := command + "|" + in.folder() + "|" + strings.Join(u.paths(in, "/a"), ","); got != want {
			t.Errorf("%s: %s", text, got)
		}
	}
	first := Use{ID: "1", Kind: "execute", Title: "bash", Input: jsontext.Value(`{"command":"ls"}`)}
	if got := first.with(Use{ID: "1", Title: "Lists files", Input: jsontext.Value(`{}`)}); got.Kind != "execute" || got.Title != "Lists files" || string(got.Input) != `{"command":"ls"}` {
		t.Errorf("%+v", got)
	}
	// What it said before and doesn't say again still counts
	first.Input = jsontext.Value(`{"command":"ls","workdir":"/a"}`)
	if got := first.with(Use{ID: "1", Kind: "other", Input: jsontext.Value(`{"command":"rm x"}`)}); got.Kind != "execute" || string(got.Input) != `{"command":"rm x","workdir":"/a"}` {
		t.Errorf("%+v", got)
	}
	if got := first.with(Use{ID: "1", Input: jsontext.Value(`"rm x"`)}); string(got.Input) != `"rm x"` {
		t.Errorf("%+v", got)
	}
	// The folder of a file is no other file
	folder := Use{Input: jsontext.Value(`{"path":"/a/b/c.go"}`)}
	folder.Locations = append(folder.Locations, struct {
		Path string `json:"path"`
	}{"/a/b"})
	if got := (Use{Kind: "delete", Locations: folder.Locations, Input: folder.Input}).paths(read(folder.Input), "/a"); len(got) != 2 {
		t.Error("a folder goes, and nobody says so:", got)
	}
	if got := folder.paths(read(folder.Input), "/a"); !slices.Equal(got, []string{"/a/b/c.go"}) {
		t.Error(got)
	}
}
