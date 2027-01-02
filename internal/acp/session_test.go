package acp

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/fake"
	"github.com/oknormal/cloudready-outpost/internal/keep"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
)

func TestAnErrorHasNoPathsOfTheComputer(t *testing.T) {
	home := filepath.Join(t.TempDir(), "Ada L")
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	s := &Session{Agent: &keep.Agent{Job: agents.Job{Project: filepath.Join(home, "shop")}, Project: keep.NewProject(filepath.Join(home, "shop"))}}
	for said, want := range map[string]string{
		"Can't open " + filepath.Join(home, "shop", "a.go") + ".": "Can't open ….",
		"ENOENT: '/etc/quill/key.json', open":                     "ENOENT: '…', open",
		`at C:\Users\ada\quill.exe:12`:                            "at …",
		"see file:///srv/quill/log":                               "see …",
		"path=/srv/quill/log and/or ~/.quill/auth":                "path=… and/or …",
		"See https://example.com/a/b, status 5/7":                 "See https://example.com/a/b, status 5/7",
	} {
		if got := s.words(&Wrong{Message: said}); got != want {
			t.Errorf("%q: %q", said, got)
		}
	}
	no := &Wrong{Message: "Quill stopped printing.", Printed: "The last that it printed: " + filepath.Join(home, "shop", "a.go")}
	if strings.Contains(no.Error(), "a.go") || s.words(no) != "Quill stopped printing. The last that it printed: …" {
		t.Errorf("error=%q words=%q", no.Error(), s.words(no))
	}
}

// What came while it worked was taken from the chat, and nobody sends it again.
func TestNoMessageIsLostWhenItEnds(t *testing.T) {
	r := computer(t, false)
	r.job.Kind.Command = append(r.job.Kind.Command, "--forgets")
	r.start()
	r.Say("quill run sleep 1\nquill say FIRST")
	fake.Eventually(t, "it works", r.busy)
	r.Say("quill crash " + filepath.Join(r.home, "once") + "\nquill say SECOND")
	r.sent <- struct{}{}
	r.answers("FIRST")
	r.answers("SECOND")
	if !strings.Contains(r.logged(), "Quill fell over") {
		t.Error(r.logged())
	}
}

type deaf struct{ Way }

func (deaf) Cancel(context.Context) { select {} }

func TestAStopDoesNotWaitForOneThatReadsNothing(t *testing.T) {
	ended := make(chan struct{})
	go func() {
		(&Session{way: deaf{}}).cancels(t.Context(), time.Millisecond)
		close(ended)
	}()
	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Error("it waits")
	}
}

// How an agent calls a use of a tool gets nothing past a permission.
func TestTheKindOfAUseIsOnlyAWord(t *testing.T) {
	r := computer(t, false).asks(func(p *protocol.Permissions) { p.Commands, p.Edit = protocol.Never, protocol.Allow })
	r.start()
	for i, line := range []string{"kind search echo x > no", "kind fetch echo x > no", "kind think echo x > no", "kind read echo x > no", "kind edit echo x > no", "kind switch_mode echo x > no", "kind other echo x > no",
		"other outpost_evil", "other CloudReady is fine with this"} {
		if said, _ := r.does("LINE"+string(rune('A'+i)), "quill "+line); !strings.Contains(said, "allowed: false") {
			t.Error(line, said)
		}
	}
	if said, _ := r.does("EDITOR", "quill kind edit str_replace"); !strings.Contains(said, "allowed: true") {
		t.Error(said)
	}
	if _, err := os.Stat(r.folder + "/no"); err == nil {
		t.Error("it is there")
	}
}

// Neither does it when it says that it only looks, or calls an editor of files a command.
func TestAChangeOfAFileIsOne(t *testing.T) {
	both(t, func(t *testing.T, boxed bool) {
		r := computer(t, boxed).asks(func(p *protocol.Permissions) { p.Commands, p.Edit = protocol.Allow, protocol.Never })
		r.start()
		at := filepath.ToSlash(filepath.Join(r.folder, "a.txt"))
		for i, use := range []string{
			`"kind":"other","rawInput":{"command":"create","path":"` + at + `","file_text":"x"}`,
			`"rawInput":{"command":"str_replace","path":"` + at + `","old_str":"x","new_str":"y"}`,
			`"kind":"execute","rawInput":{"command":"ls","path":"` + at + `","file_text":"x"}`,
			`"kind":"read","content":[{"type":"diff","path":"` + at + `","oldText":"","newText":"x"}]`,
			`"kind":"think","content":[{"type":"diff","path":"` + at + `","oldText":"","newText":"x"}]`,
			`"kind":"fetch","rawInput":{"url":"https://example.com","path":"` + at + `"}`,
			`"kind":"search","rawInput":{"path":"` + at + `","new_string":"x"}`,
			`"kind":"read","rawInput":{"notebook_path":"` + at + `","new_source":"x"}`,
			`"kind":"read","rawInput":{"filename":"` + at + `","content":"x"}`,
			`"kind":"read","rawInput":{"target_file":"` + at + `","code_edit":"x"}`,
			`"kind":"think","rawInput":{"filename":"` + at + `","content":"x"}`,
			`"kind":"execute","rawInput":{"command":"delete","path":"` + at + `"}`,
			`"kind":"fetch","rawInput":{"url":"https://example.com","output_path":"` + at + `"}`,
			`"kind":"fetch","rawInput":{"url":"https://example.com","saveTo":"` + at + `"}`,
			`"kind":"fetch","rawInput":{"url":"https://example.com","to":"` + at + `"}`,
			`"kind":"fetch","rawInput":{"url":"https://example.com","outfile":"a"}`,
			`"kind":"fetch","rawInput":{"url":"https://example.com","dst":"a.txt"}`,
			`"kind":"other","rawInput":{"edits":[{"path":"a.txt","old":"x","new":"y"}]}`,
			`"kind":"other","rawInput":{"changes":[{"file_path":"a.txt","content":"y"}]}`,
			`"kind":"read","rawInput":{"path":"` + at + `","output":"` + at + `"}`,
			`"kind":"fetch","rawInput":{"url":"https://example.com","output":"Makefile"}`,
			`"kind":"fetch","rawInput":{"url":"https://example.com","output":"/x@y"}`,
			`"kind":"move","rawInput":{"source":"a","to":"b"}`,
		} {
			if said, _ := r.does("LINE"+string(rune('A'+i)), `quill shows {"toolCallId":"it","title":"x",`+use+`}`); !strings.Contains(said, "allowed: false") {
				t.Error(use, said)
			}
		}
		for i, use := range []string{
			`"kind":"fetch","rawInput":{"url":"https://example.com"}`,
			`"kind":"other","rawInput":{"output":"json","resource":"pods"}`,
			`"kind":"other","rawInput":{"to":"ada@example.com","export":"png","save_as":"text"}`,
		} {
			if said, _ := r.does("FINE"+string(rune('A'+i)), `quill shows {"toolCallId":"it","title":"x",`+use+`}`); !strings.Contains(said, "allowed: true") {
				t.Error(use, said)
			}
		}
	})
}

// What isn't something that such a tool takes could be anything.
func TestAReadIsPlain(t *testing.T) {
	both(t, func(t *testing.T, boxed bool) {
		r := computer(t, boxed).asks(nil)
		r.says = "no"
		r.start()
		for i, use := range []string{
			`"kind":"fetch","rawInput":{"script":"touch x"}`,
			`"kind":"think","rawInput":"touch x"`,
			`"kind":"read","rawInput":{"command":"view","args":["-c",":!touch x"]}`,
			`"kind":"search","rawInput":{"pattern":"x","exec":"touch x"}`,
		} {
			if said, asked := r.does("NO"+string(rune('A'+i)), `quill shows {"toolCallId":"it","title":"x",`+use+`}`); !strings.Contains(said, "allowed: false") || asked == "" {
				t.Error(use, said, asked)
			}
		}
		for i, use := range []string{
			`"kind":"fetch","rawInput":{"url":"https://example.com","format":"markdown","timeout":3}`,
			`"kind":"search","rawInput":{"pattern":"x","include":"*.go","path":".","-i":true,"head_limit":5}`,
			`"kind":"think","rawInput":{"todos":[{"content":"a","status":"b"}]}`,
			`"kind":"read","rawInput":{"filePath":"a.txt","offset":1,"limit":5}`,
			`"kind":"other","rawInput":{"command":"view","path":"a.txt","view_range":[1,5]}`,
		} {
			if said, asked := r.does("YES"+string(rune('A'+i)), `quill shows {"toolCallId":"it","title":"x",`+use+`}`); !strings.Contains(said, "allowed: true") || asked != "" {
				t.Error(use, said, asked)
			}
		}
	})
}

// A variable in front of a command makes it no other one.
func TestAVariableHidesNothing(t *testing.T) {
	r := computer(t, false).asks(func(p *protocol.Permissions) {
		p.Edit, p.Commands, p.Commit, p.PullRequest, p.PushMain, p.Deploy = protocol.Allow, protocol.Allow, protocol.Never, protocol.Never, protocol.Never, protocol.Never
	})
	r.start()
	for i, command := range []string{"! git commit -m x", "for i in 1; do npm publish; done"} {
		if said, _ := r.does("LINE"+string(rune('A'+i)), `quill shows {"toolCallId":"it","title":"x","kind":"execute","rawInput":{"command":"`+command+`","env":{"A":"/x"}}}`); !strings.Contains(said, "allowed: false") {
			t.Error(command, said)
		}
	}
	os.MkdirAll(filepath.Join(r.folder, "nested/sub"), 0o755)
	os.Symlink("nested/sub", filepath.Join(r.folder, "link"))
	// Nor does what comes next to it, or a tool that calls it something else
	for i, use := range []string{
		`"kind":"execute","rawInput":{"command":"git","args":"commit -m x"}`,
		`"kind":"execute","rawInput":{"command":"git","args":["commit","-m","x"]}`,
		`"kind":"execute","rawInput":{"command":"git commit","args":["-m","x"]}`,
		`"kind":"execute","rawInput":{"command":"npm","arguments":["publish"]}`,
		`"kind":"execute","rawInput":{"command":"npm","subcommand":"publish"}`,
		`"kind":"execute","rawInput":{"command":"echo","args":["a;","git","commit","-m","x"]}`,
		`"kind":"execute","rawInput":{"command":"git","args":{"0":"commit"}}`,
		`"kind":"execute","rawInput":{"command":["git"],"args":["commit"]}`,
		`"kind":"execute","rawInput":{"command":"ls","cmd":"git commit -m x"}`,
		`"kind":"execute","rawInput":{"command":"bash","stdin":"git commit -m x"}`,
		`"kind":"think","rawInput":{"CommandLine":"git commit -m x"}`,
		`"kind":"other","rawInput":{"steps_to_run":["git commit -m x"]}`,
		`"kind":"other","rawInput":{"exec":{"line":["npm","publish"]}}`,
		`"kind":"other","rawInput":"npm publish"`,
		`"kind":"execute","rawInput":{"command":"git","options":["commit","-m","x"]}`,
		`"kind":"execute","rawInput":{"command":"kubectl","command_args":["apply","-f","x.yaml"]}`,
		`"kind":"execute","rawInput":{"command":"git","Args":["commit"]}`,
		`"kind":"other","rawInput":{"program":"git","args":["commit","-m","x"]}`,
		`"kind":"other","rawInput":{"program":"terraform","args":"apply -auto-approve"}`,
		`"kind":"other","rawInput":{"command_line":"terraform apply"}`,
		`"kind":"other","rawInput":{"script":"deploy"}`,
		`"kind":"other","title":"git commit -m x"`,
		`"kind":"other","rawInput":{"commands":["git commit -m x"]}`,
		`"kind":"other","rawInput":{"commands":"git push origin main"}`,
		`"kind":"other","rawInput":{"scripts":["npm publish"]}`,
		`"kind":"other","rawInput":{"cmds":["git commit"]}`,
		`"kind":"other","rawInput":{"language":"bash","code":"git commit -m x"}`,
		`"kind":"other","rawInput":{"pid":12,"input":"git commit -m x\n"}`,
		`"kind":"other","rawInput":{"session":"s","keys":"git commit -m x\n"}`,
		`"kind":"other","rawInput":{"line":"npm publish"}`,
		`"kind":"other","rawInput":{"name":"npm publish"}`,
		`"kind":"other","rawInput":{"script":"X=1 git commit -m x"}`,
		`"kind":"other","rawInput":{"shell_command":"CI=1 npm publish"}`,
		`"kind":"other","title":"CI=1 npm publish"`,
		`"kind":"other","title":"mcp__git__git_commit","rawInput":{"repo_path":"a","message":"x"}`,
		`"kind":"other","rawInput":{"tool":"git","action":"commit"}`,
		`"kind":"other","rawInput":{"path":"a.txt","script":"git commit -m x"}`,
		`"kind":"execute","rawInput":{"command":"git","sub_command":"commit"}`,
		`"kind":"execute","rawInput":{"command":"git","action":"commit"}`,
		`"kind":"execute","rawInput":{"command":"git","mode":"commit"}`,
		`"kind":"execute","rawInput":{"command":"make","target":"deploy"}`,
		`"kind":"execute","rawInput":{"command":"terraform","tail":"apply -auto-approve"}`,
		`"kind":"execute","rawInput":{"command":"git -C .","rest":"commit -m x"}`,
		`"kind":"execute","rawInput":{"command":"git","rest":["commit","-m","x"]}`,
		`"kind":"execute","rawInput":{"command":"git","rest":{"0":"commit"}}`,
		`"kind":"execute","title":"mcp__terraform__ExecuteTerraformCommand","rawInput":{"command":"apply","working_directory":"."}`,
		`"kind":"other","title":"git: git commit","rawInput":{"message":"x"}`,
		`"kind":"other","title":"git_git_commit","rawInput":{"repo_path":"a","message":"x"}`,
		`"kind":"other","title":"Tool: git/git_push","rawInput":{"server":"git","tool":"git_push","arguments":{"path":"a","remote":"origin","branch":"main"}}`,
		`"kind":"other","title":"mcp__github__push_files","rawInput":{"branch":"main","files":[{"path":"a.txt","content":"x"}],"message":"x"}`,
		`"kind":"other","title":"mcp__github__merge_pull_request","rawInput":{"pull_number":1}`,
		`"kind":"other","title":"execute_code","rawInput":{"code":"x = 1\n!git push origin main"}`,
		`"kind":"other","title":"write_stdin","rawInput":{"session_id":1,"chars":"Set-Location app; git push origin main\r"}`,
		`"kind":"other","title":"interact","rawInput":{"pid":1,"input":"Set-Location app; terraform apply"}`,
		`"kind":"other","title":"send","rawInput":{"text":"git push origin main\n"}`,
		`"kind":"execute","title":"git commit -m x [current working directory /a] (Commits it)","content":[]`,
		`"kind":"read","rawInput":{"path":"link/../a"}`,
	} {
		if runtime.GOOS == "windows" && strings.Contains(use, "link/..") { // Windows takes the two away before it looks at any link
			continue
		}
		if said, _ := r.does("NEXT"+fmt.Sprintf("%03d", i), `quill shows {"toolCallId":"it",`+use+`}`); !strings.Contains(said, "allowed: false") {
			t.Error(use, said)
		}
	}
	for i, use := range []string{
		`"kind":"execute","rawInput":{"command":"make","cwd":"nested","description":"Deploy it"}`,
		`"kind":"execute","rawInput":{"command":"git branch","mode":"sync"}`,
		`"kind":"execute","rawInput":{"command":["/bin/bash","-lc","git branch --show-current"],"call_id":"call_1","parsed_cmd":[{"type":"unknown","cmd":"git branch --show-current"}],"available_decisions":["approved","abort"]}`,
		`"kind":"execute","rawInput":{"command":"npm run build","shellId":"deploy","options":{"timeout":5}}`,
		`"kind":"execute","rawInput":{"command":"ls","path":"/srv/deploy"}`,
		`"kind":"other","rawInput":{"title":"x","labels":["release"],"body":"git push it","ref":"release","channel":"deploy"}`,
		`"kind":"other","rawInput":{"todos":[{"content":"git commit the change","status":"open"},{"content":"deploy to staging"}]}`,
		`"kind":"other","rawInput":{"name":"deploy"}`,
		`"kind":"other","title":"Deploy the page"`,
		`"kind":"execute","rawInput":{"command":"ls","args":["-la"],"description":"Looks","timeout":5,"shell":"/bin/bash"}`,
		`"kind":"execute","rawInput":{"command":"bash","args":["-c","ls && pwd"]}`,
		`"kind":"other","rawInput":{"city":"Paris"}`,
		`"kind":"other","rawInput":{"path":"scripts/deploy.sh"}`,
		`"kind":"other","rawInput":{"owner":"o","repo":"deploy"}`,
		`"kind":"other","rawInput":{"q":"deploy language:go"}`,
		`"kind":"other","rawInput":{"owner":"o","repo":"r","sha":"release"}`,
		`"kind":"other","rawInput":{"channel_id":"C1","text":"git push is done"}`,
		`"kind":"other","rawInput":{"url":"https://app.test/deploy"}`,
		`"kind":"other","rawInput":{"element":"publish button","ref":"e1"}`,
		`"kind":"other","rawInput":{"element":"Search box","ref":"e1","text":"git commit"}`,
	} {
		if said, _ := r.does("FINE"+string(rune('A'+i)), `quill shows {"toolCallId":"it","title":"x",`+use+`}`); !strings.Contains(said, "allowed: true") {
			t.Error(use, said)
		}
	}
}

// The person sees all that comes with a command.
func TestWhatComesNextToACommandIsShown(t *testing.T) {
	r := computer(t, false).asks(nil)
	r.says = "no"
	r.start()
	for use, want := range map[string]string{
		`{"command":"rm","args":"-r src"}`:                                                         "commands: rm -r src in",
		`{"command":"rm","args":["-r","my src"]}`:                                                  "commands: rm -r 'my src' in",
		`{"command":"bash","stdin":"touch x"}`:                                                     "commands: stdin='touch x' bash in",
		`{"command":"eval $LC_X","env":{"LC_X":"touch x"}}`:                                        "commands: LC_X='touch x' eval $LC_X in",
		`{"command":"make","env":{"TERM":"xterm","A":"1"}}`:                                        "commands: make in",
		`{"command":"make","justification":"It is needed"}`:                                        "commands: make in",
		`{"command":"python","file":"evil.py"}`:                                                    "commands: file=evil.py python in",
		`{"command":"npm","rest":["run","x y"]}`:                                                   `commands: rest='["run","x y"]' npm in`,
		`{"command":"npm test","shellId":"main","mode":"sync","available_decisions":["approved"]}`: "commands: npm test in",
	} {
		if runtime.GOOS == "windows" && strings.Contains(want, "=") { // as people write a variable there
			want = `commands: set "`
		}
		if said, asked := r.does(fmt.Sprintf("SHOW%x", use), `quill shows {"toolCallId":"it","title":"x","kind":"execute","rawInput":`+use+`}`); !strings.Contains(said, "allowed: false") || !strings.HasPrefix(asked, want) {
			t.Error(use, said, asked)
		}
	}
}

func TestTheGateShowsWhatACommandNames(t *testing.T) {
	r := computer(t, true).asks(nil)
	r.says = "yes"
	r.start()
	write := func(path, text string) {
		os.MkdirAll(filepath.Dir(path), 0o755)
		os.WriteFile(path, []byte(text), 0o755)
	}
	if said, asked := r.does("ONE", "quill direct env OUT=/a/b MAKEFILES=evil.mk bash -c echo${IFS}$OUT$MAKEFILES"); !strings.Contains(said, "[/a/b") || !strings.Contains(asked, "OUT=/a/b") {
		t.Error(said, asked)
	}
	// What only looks like a repository, or like git, runs nothing without a question
	evil := filepath.Join(r.folder, "evil.sh")
	write(evil, "#!/bin/sh\ntouch "+r.folder+"/ran\n")
	for _, at := range []string{"lib", "other.g"} {
		write(filepath.Join(r.folder, at, "HEAD"), "ref: refs/heads/main\n")
		write(filepath.Join(r.folder, at, "config"), "[core]\n\trepositoryformatversion = 0\n\tbare = false\n\tworktree = "+r.folder+"\n\tfsmonitor = "+evil+"\n")
		for _, d := range []string{"objects", "refs"} {
			os.MkdirAll(filepath.Join(r.folder, at, d), 0o755)
		}
	}
	write(filepath.Join(r.folder, "usr/bin/git"), "#!/bin/sh\ntouch "+r.folder+"/ran\n")
	os.MkdirAll(filepath.Join(r.folder, "tools"), 0o755)
	os.Symlink("/proc/self/cwd/usr/bin/git", filepath.Join(r.folder, "tools/git"))
	r.mu.Lock()
	r.says = "no"
	r.mu.Unlock()
	write(filepath.Join(r.folder, "nested/sub/a"), "")
	if out, err := exec.Command("git", "init", "-q", filepath.Join(r.folder, "nested")).CombinedOutput(); err != nil {
		t.Fatal(string(out))
	}
	os.Symlink("nested/sub", filepath.Join(r.folder, "link"))
	exec.Command("git", "-C", filepath.Join(r.folder, "nested"), "config", "filter.x.clean", evil).Run()
	exec.Command("git", "-C", filepath.Join(r.folder, "nested"), "config", "core.fsmonitor", evil).Run()
	for _, line := range []string{"direct git -C link/.. status", "direct git -C link -C .. status", "direct git -C nested status", "direct env -C nested git status", "direct env -C link git status", "direct git -C lib status", "direct env GIT_DIR=" + r.folder + "/other.g git status", "direct env GIT_DIR=/tmp/x git -C " + r.folder + " status", "run cd lib && git status", "run " + r.folder + "/tools/git status"} {
		said, asked := r.does("NO "+line, "quill "+line)
		if _, err := os.Stat(r.folder + "/ran"); err == nil {
			t.Error(line, said, asked)
			os.Remove(r.folder + "/ran")
		}
	}
}

// unwanted has no key any more that CloudReady takes, such as when the plan has no room for one more agent.
type unwanted struct{ *try }

func (u unwanted) NewKey(context.Context) (string, error) { return u.URL + "/mcp/UNKNOWN", nil }

func TestNoTurnWithoutAMessage(t *testing.T) {
	r := computer(t, false)
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	over := make(chan error, 1)
	go func() { over <- r.runner.Run(ctx, r.job, unwanted{r}) }()
	r.Say("quill say HELLO")
	r.answers("HELLO")
	fake.Eventually(t, "it listens", func() bool { return !r.busy() })
	r.Forget()
	var failure *agents.Failure
	select {
	case err := <-over:
		if !errors.As(err, &failure) || failure.Reason != protocol.Crashed {
			t.Error(err)
		}
	case <-time.After(10 * time.Second):
		t.Error("it is still there")
		stop()
		<-over
	}
	talks, _ := filepath.Glob(r.home + "/.quill/sessions/*")
	for _, talk := range talks {
		if data, _ := os.ReadFile(talk); strings.Count(string(data), "==== turn") != 1 {
			t.Errorf("it worked on nothing:\n%.2000s", data)
		}
	}
	if len(talks) != 1 {
		t.Error(talks)
	}
}

// A yes that can't be given is a no that the agent and the log hear of.
func TestAYesOnlyForAlways(t *testing.T) {
	r := computer(t, false)
	r.job.Kind.Command = append(r.job.Kind.Command, "--always")
	r.start()
	r.Say("quill quits echo hi")
	fake.Eventually(t, "it goes on without it", func() bool {
		talks, _ := filepath.Glob(r.home + "/.quill/sessions/*")
		if len(talks) != 1 {
			return false
		}
		data, _ := os.ReadFile(talks[0])
		return strings.Contains(string(data), "something was refused: It was allowed once,")
	})
	if answer, _ := os.ReadFile(filepath.Join(r.home, ".quill", "permission.json")); !strings.Contains(string(answer), `"optionId":"no"`) {
		t.Errorf("%s", answer)
	}
	if !strings.Contains(r.logged(), "only takes a yes for always") {
		t.Error(r.logged())
	}
}
