package acp

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/fake"
	"github.com/oknormal/cloudready-outpost/internal/keep"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/sandbox"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

// The variables are those of the tests of the sandbox. See internal/claude.
var self, quill string

// ending is that of a program.
var ending = map[bool]string{true: ".exe"}[runtime.GOOS == "windows"]

func TestMain(m *testing.M) {
	if tools := os.Getenv("OUTPOST_TEST_TOOLS"); tools != "" {
		os.Setenv("PATH", tools+string(filepath.ListSeparator)+os.Getenv("PATH"))
	}
	dir, err := os.MkdirTemp("", "op-acp-")
	if err != nil {
		panic(err)
	}
	self, quill = filepath.Join(dir, "self"+ending), filepath.Join(dir, "quill"+ending)
	if built := os.Getenv("OUTPOST_TEST_BUILT"); built != "" {
		self, quill = filepath.Join(built, "self-acp"+ending), filepath.Join(built, "quill"+ending)
	} else {
		build := map[string]string{self: "./testdata/self", quill: "./testdata/quill"}
		if built := os.Getenv("OUTPOST_TEST_ACP_SELF"); built != "" { // one that has an AppArmor profile
			delete(build, self)
			self = built
		}
		for to, from := range build {
			build := exec.Command("go", "build", "-o", to, from)
			build.Env = append(os.Environ(), "CGO_ENABLED=0")
			if out, err := build.CombinedOutput(); err != nil {
				panic(string(out))
			}
		}
	}
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

// try is a computer with a home folder of its own, a chat, and one agent. It is the agents.Host too.
type try struct {
	*testing.T
	*fake.Chat
	home, folder string
	job          agents.Job
	runner       *Runner
	stop         context.CancelFunc
	over         chan error

	mu       sync.Mutex
	log      []string
	needs    []string
	until    time.Time // of the last one
	asked    []string  // what the person was asked
	says     string    // what they answer: yes, no, or nothing at all
	sessions []string
	working  bool
	keys     int
	back     chan struct{}
	now      chan struct{}
	sent     chan struct{}
	helpers  []settings.Kind
	help     func(ctx context.Context, agent, prompt, folder string) (string, error)
	host     agents.Host // in place of this one, when it isn't nil
}

func (r *try) Running(session string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.sessions = append(r.sessions, session)
}
func (r *try) Working(is bool)              { r.mu.Lock(); defer r.mu.Unlock(); r.working = is }
func (r *try) Left(bool)                    {}
func (r *try) May() settings.Settings       { return r.job.Settings }
func (r *try) Page(func() error)            {}
func (r *try) Refused(string)               {}
func (r *try) Project(string) error         { return nil }
func (r *try) Wake()                        {}
func (r *try) Interrupted() <-chan struct{} { return r.now }
func (r *try) Notified() <-chan struct{}    { return r.sent }
func (r *try) Reconnected() <-chan struct{} { r.mu.Lock(); defer r.mu.Unlock(); return r.back }

// Ask says what the test wants, or waits until the question is taken back.
func (r *try) Ask(ctx context.Context, of protocol.Asked, exact, folder string, _ ...protocol.Why) (agents.Answer, error) {
	r.mu.Lock()
	r.asked = append(r.asked, fmt.Sprintf("%s: %s in %s", of, slashes(exact), strings.TrimPrefix(slashes(folder), slashes(r.home)+"/")))
	says := r.says
	r.mu.Unlock()
	if says == "" {
		<-ctx.Done()
		r.mu.Lock()
		defer r.mu.Unlock()
		r.asked = append(r.asked, "taken back")
		return agents.Answer{}, ctx.Err()
	}
	return agents.Answer{Allow: says == "yes"}, nil
}

// slashes makes a text of Windows the same as elsewhere.
func slashes(text string) string {
	if runtime.GOOS == "windows" {
		return strings.ReplaceAll(text, `\`, "/")
	}
	return text
}

// questions are those since the last call.
func (r *try) questions() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	asked := strings.Join(r.asked, " | ")
	r.asked = nil
	return asked
}
func (r *try) AskAddress(ctx context.Context, of protocol.Asked, exact, folder string) (agents.Answer, error) {
	return r.Ask(ctx, of, exact, folder)
}
func (r *try) AskLogins(context.Context, []string, string, string, ...protocol.Why) (agents.Answer, error) {
	return agents.Answer{}, errors.New("nobody is here")
}
func (r *try) Choose(context.Context) (protocol.Choice, error) { return "", agents.ErrCantAsk }
func (r *try) Needs(kind protocol.Need, until time.Time, says ...string) func() {
	r.mu.Lock()
	r.until = until
	r.mu.Unlock()
	note := func(what string) { r.mu.Lock(); defer r.mu.Unlock(); r.needs = append(r.needs, what) }
	note(strings.TrimSpace("+" + string(kind) + " " + strings.Join(says, " ")))
	return func() { note("-" + string(kind)) }
}
func (r *try) NewKey(context.Context) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.keys++
	return r.Address(fmt.Sprintf("NEWKEY%d", r.keys)), nil
}
func (r *try) Log(f string, v ...any) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.log = append(r.log, fmt.Sprintf(f, v...))
}
func (r *try) logged() string { r.mu.Lock(); defer r.mu.Unlock(); return strings.Join(r.log, "\n") }
func (r *try) busy() bool     { r.mu.Lock(); defer r.mu.Unlock(); return r.working }

// computer has Quill and its login, and others. Nothing runs yet.
func computer(t *testing.T, boxed bool) *try {
	t.Helper()
	if boxed {
		fake.Holds(t)
		if p := sandbox.Problems(t.Context()); len(p) > 0 {
			if os.Getenv("OUTPOST_TEST_REQUIRE") != "" {
				t.Fatal(p)
			}
			t.Skip(p)
		}
	}
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	store := settings.Store{Folder: filepath.Join(home, ".config", "cloudready-outpost")}
	t.Setenv("OUTPOST_HOME", store.Folder)
	r := &try{T: t, Chat: fake.NewChat(t), home: home, folder: filepath.Join(home, "dev", "shop"), back: make(chan struct{}), now: make(chan struct{}, 1), sent: make(chan struct{}, 1),
		runner: &Runner{Keeper: &keep.Keeper{Store: store, Self: self}, Version: "1.2.3", Patience: 2 * time.Second}}
	r.write(".quill/login", "SECRET-OF-QUILL")
	r.write(".claude/.credentials.json", "SECRET-OF-ANOTHER")
	r.write(".ssh/id", "SECRET-KEY")
	r.write("dev/shop/README.md", "A shop\n")
	r.write("dev/shop/AGENTS.md", "The code word is TANGERINE.\n")
	program, err := os.ReadFile(quill)
	if err != nil {
		t.Fatal(err)
	}
	r.write("apps/quill-1.0/quill"+ending, string(program))
	os.Chmod(filepath.Join(home, "apps/quill-1.0/quill"+ending), 0o700)
	if _, err := store.Change(func(*settings.Settings) error { return nil }); err != nil {
		t.Fatal(err)
	}
	may := settings.Defaults()
	may.Permissions = protocol.Permissions{Edit: protocol.Allow, Commands: protocol.Allow, Commit: protocol.Allow, PullRequest: protocol.Allow, PushMain: protocol.Allow, Deploy: protocol.Allow, Internet: protocol.Allow}
	r.job = agents.Job{Start: "start_1", Product: protocol.Product{ID: "prod_shop", Name: "Shop"}, Address: r.Address("FIRSTKEY"), Folder: r.folder, Project: r.folder, Settings: may, Sandbox: protocol.SandboxOff,
		Kind: settings.Kind{ID: "quill", Name: "Quill", Way: settings.WayACP, Command: []string{filepath.Join(home, "apps/quill-1.0/quill"+ending), "acp"}, Login: []string{filepath.Join(home, ".quill")}, On: true}}
	if boxed {
		r.job.Sandbox = protocol.SandboxOn
	}
	return r
}

func (r *try) write(path, text string) {
	r.Helper()
	path = filepath.Join(r.home, path)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		r.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		r.Fatal(err)
	}
}

func (r *try) start() *try {
	r.Helper()
	ctx, stop := context.WithCancel(r.Context())
	r.stop, r.over = stop, make(chan error, 1)
	host := agents.Host(r)
	if r.host != nil {
		host = r.host
	}
	go func() { r.over <- r.runner.Run(ctx, r.job, host) }()
	r.Cleanup(func() {
		stop()
		if r.over != nil {
			r.ends()
		}
	})
	return r
}

func (r *try) ends() error {
	r.Helper()
	select {
	case err := <-r.over:
		r.over = nil
		return err
	case <-time.After(30 * time.Second):
		r.Fatalf("it didn't end. %s", r.logged())
		return nil
	}
}

// answers waits for something new in the chat that has this in it.
func (r *try) answers(part string) string {
	r.Helper()
	found := ""
	defer func() {
		if r.Failed() {
			r.Logf("in the chat:\n%s\nlog:\n%s", strings.Join(r.Said(), "\n"), r.logged())
		}
	}()
	fake.Eventually(r.T, "an answer with "+part, func() bool {
		said := r.Said()
		i := slices.IndexFunc(said, func(s string) bool { return strings.Contains(s, part) })
		if i >= 0 {
			found = said[i]
		}
		return i >= 0
	})
	return found
}

func both(t *testing.T, test func(t *testing.T, boxed bool)) {
	t.Run("without a sandbox", func(t *testing.T) { test(t, false) })
	t.Run("in the sandbox", func(t *testing.T) { test(t, true) })
}

func TestAnAgentThatNobodyKnows(t *testing.T) {
	both(t, func(t *testing.T, boxed bool) {
		r := computer(t, boxed)
		r.start()
		// What it writes is the answer, when it uses no tool for that
		r.Say("quill say Hello from Quill")
		r.answers(`reply {"text":"Hello from Quill"}`)
		// Otherwise only the tool is
		r.Say("quill tool cloudready ask {\"text\":\"Which one?\"}\nquill say Done with it")
		r.answers(`ask {"text":"Which one?"}`)
		// It is the same talk, and it was told where it is once
		r.Say("quill turns")
		r.answers("3 turns")
		talks, _ := filepath.Glob(r.home + "/.quill/sessions/*")
		if len(talks) != 1 {
			t.Fatal(talks)
		}
		data, _ := os.ReadFile(talks[0])
		first, rest, _ := strings.Cut(strings.TrimPrefix(string(data), "==== turn"), "==== turn")
		for _, part := range []string{"# Where you are", "TANGERINE", "the last thing that you write in a turn is your answer", "Hello from Quill"} {
			if !strings.Contains(first, part) {
				t.Errorf("the first turn has no %q", part)
			}
		}
		if strings.Contains(first, "WebFetch") || strings.Contains(first, "Claude Code") || strings.Contains(first, "call listen again") || strings.Contains(rest, "# Where you are") {
			t.Error("it was told:", string(data))
		}
		if got := strings.Contains(first, "You are in a sandbox"); got != boxed {
			t.Error("it was told of a sandbox:", got)
		}
		for _, s := range r.Said() {
			if strings.Contains(s, "Done with it") {
				t.Error("it said this twice")
			}
		}
		// The tools of both
		r.Say("quill tools cloudready\nquill tools outpost")
		got := r.answers("pull_request")
		if strings.Contains(got, "sent_now") || !strings.Contains(got, "Not needed here") || !strings.Contains(got, "You don't have to listen") {
			t.Error(got)
		}
		r.Say("quill tool cloudready listen {}\nquill say LISTENED")
		if got := r.answers("LISTENED"); !strings.Contains(got, "comes by itself") {
			t.Error(got)
		}
		r.Say("quill tool outpost push {\"branch\":\"none\"}\nquill say PUSHED")
		if got := r.answers("PUSHED"); !strings.Contains(got, `\"isError\":true`) {
			t.Error(got)
		}
		fake.Eventually(t, "it listens", func() bool { return !r.busy() })
		if r.Pings() == 0 {
			t.Error("CloudReady asked whether anyone is there, and nobody answered")
		}
		r.stop()
		r.ends()
		if left, _ := filepath.Glob(r.runner.Store.Agents() + "/*"); len(left) > 0 {
			t.Error("this stays:", left)
		}
	})
}

func TestWhatAnUnknownAgentCanOpen(t *testing.T) {
	r := computer(t, true)
	r.start()
	r.Say("quill open " + r.home + "/.quill/login")
	r.answers("[SECRET-OF-QUILL] <nil>")
	r.Say("quill open " + r.folder + "/README.md")
	r.answers("[A shop] <nil>")
	for _, closed := range []string{".claude/.credentials.json", ".ssh/id"} {
		r.Say("quill open " + r.home + "/" + closed)
		if runtime.GOOS == "windows" {
			r.answers("[] open ")
		} else {
			r.answers("[] open " + r.home + "/" + closed + ": no such file or directory")
		}
	}
	r.Say(fmt.Sprintf("quill run cat %[1]s/.quill/login; cat %[1]s/.ssh/id; ls -A ~; echo new > made; cat README.md\nquill say COMMANDS", r.home))
	got := r.answers("COMMANDS")
	if strings.Contains(got, "SECRET") || !strings.Contains(got, "A shop") {
		t.Error("a command:", got)
	}
	if data, _ := os.ReadFile(r.folder + "/made"); string(data) != "new\n" {
		t.Error("a command can't write in the folder")
	}
	if runtime.GOOS != "linux" {
		return
	}
	// Neither has the key of the chat, and no command reaches the tools
	r.Say("quill run cat /proc/[0-9]*/environ /proc/[0-9]*/cmdline | tr '\\0' '\\n' | grep -c FIRST[K]EY; ls " + r.runner.Store.Agents() + "; echo KEYS\n")
	if got := r.answers("KEYS"); !strings.Contains(got, `[0\n`) || !strings.Contains(got, "No such file") {
		t.Error(got)
	}
	r.stop()
	r.ends()
	if data, _ := os.ReadFile(r.home + "/.quill/login"); string(data) != "SECRET-OF-QUILL" {
		t.Error("its login changed")
	}
}

func TestTheKeyIsNowhere(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("there is no /proc")
	}
	r := computer(t, false)
	r.start()
	r.Say("quill run cat /proc/$PPID/environ /proc/$PPID/cmdline | tr '\\0' '\\n' | grep -c FIRSTKEY; echo KEYS")
	if got := r.answers("KEYS"); !strings.Contains(got, `[0\n`) {
		t.Error(got)
	}
}

func TestMessagesWhileItWorks(t *testing.T) {
	r := computer(t, false)
	r.start()
	// One goes along with the next answer of a tool
	r.Say("quill run sleep 2\nquill tool cloudready thinking {\"label\":\"x\"}\nquill say FIRST")
	fake.Eventually(t, "it works", r.busy)
	r.Say("and ORANGES please")
	r.sent <- struct{}{}
	if got := r.answers("FIRST"); !strings.Contains(got, "ORANGES") || !strings.Contains(got, "Meanwhile") {
		t.Error(got)
	}
	// Or it is the next turn, when no tool was used
	r.Say("quill run sleep 1\nquill say SECOND")
	fake.Eventually(t, "it works", r.busy)
	r.Say("quill say THIRD")
	r.sent <- struct{}{}
	r.answers("SECOND")
	r.answers("THIRD")
	// One to read now ends the turn, and nothing of that turn is said
	r.Say("quill say NEVER\nquill wait")
	fake.Eventually(t, "it works", r.busy)
	time.Sleep(200 * time.Millisecond)
	r.Say("quill say FOURTH")
	r.now <- struct{}{}
	r.answers("FOURTH")
	for _, s := range r.Said() {
		if strings.Contains(s, "NEVER") {
			t.Error(s)
		}
	}
}

// What a tool brings along is lost when the agent doesn't wait for it any more.
func TestNoMessageGoesToAnAbandonedTool(t *testing.T) {
	r := computer(t, false)
	r.start()
	r.Say("quill abandon cloudready simulate {}\nquill say FIRST")
	r.answers("FIRST")
	r.Say("quill run sleep 2\nquill say SECOND")
	fake.Eventually(t, "it works", r.busy)
	r.Say("quill say THIRD")
	r.sent <- struct{}{}
	r.answers("SECOND")
	r.answers("THIRD")
}

// A session that begins while CloudReady is away would begin without its tools.
func TestBeginsOnceCloudReadyIsThere(t *testing.T) {
	r := computer(t, false)
	r.Down(true)
	back := time.AfterFunc(2*time.Second, func() { r.Down(false) })
	r.start()
	fake.Eventually(t, "it has a session", func() bool { r.mu.Lock(); defer r.mu.Unlock(); return len(r.sessions) == 1 })
	if back.Stop() {
		t.Error("it didn't wait for CloudReady")
	}
	r.Say("quill say HELLO")
	r.answers("HELLO")
}

func TestItEndsByItself(t *testing.T) {
	r := computer(t, false)
	r.start()
	r.Say("quill crash")
	fake.Eventually(t, "it is there again", func() bool { r.mu.Lock(); defer r.mu.Unlock(); return len(r.sessions) == 2 })
	if r.sessions[0] != r.sessions[1] {
		t.Error("it didn't go on with its session:", r.sessions)
	}
	if !strings.Contains(r.logged(), "Quill fell over") {
		t.Error(r.logged())
	}
	r.Say("quill turns")
	r.answers("3 turns") // with the one that says that it was started again
	r.Say("quill crash")
	var failure *agents.Failure
	if err := r.ends(); !errors.As(err, &failure) || failure.Reason != protocol.Crashed {
		t.Error(err)
	}
}

func TestItCrashesNowAndThen(t *testing.T) {
	r := computer(t, false)
	r.runner.Steady = time.Millisecond
	r.start()
	for n := 1; n < 4; n++ {
		word := fmt.Sprintf("DONE-%d-", n)
		r.Say("quill say " + word)
		r.answers(word)
		fake.Eventually(t, "turn finished", func() bool { return !r.busy() })
		r.Say("quill crash")
		fake.Eventually(t, fmt.Sprintf("life %d", n+1), func() bool {
			r.mu.Lock()
			defer r.mu.Unlock()
			return len(r.sessions) == n+1
		})
		fake.Eventually(t, "recovery finished", func() bool { return !r.busy() })
	}
	r.Say("quill crash") // nothing from the person succeeded since the last crash
	var failure *agents.Failure
	if err := r.ends(); !errors.As(err, &failure) || failure.Reason != protocol.Crashed {
		t.Error(err)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.sessions) != 4 {
		t.Errorf("got %d sessions, want 4", len(r.sessions))
	}
}

func TestATurnFails(t *testing.T) {
	r := computer(t, false)
	r.start()
	r.Say("quill fail")
	needs := func() string { r.mu.Lock(); defer r.mu.Unlock(); return strings.Join(r.needs, " ") }
	fake.Eventually(t, "the person hears that", func() bool { return needs() == "+turn-failed The model is busy" })
	r.Say("quill say Better now")
	r.answers("Better now")
	if needs() != "+turn-failed The model is busy -turn-failed" || strings.Contains(r.logged(), "started once more") {
		t.Error(needs(), r.logged())
	}
	r.Say("quill login")
	var failure *agents.Failure
	if err := r.ends(); !errors.As(err, &failure) || failure.Reason != protocol.NotLoggedIn {
		t.Error(err)
	}
}

// What it wrote before is no answer then, and nothing at all isn't one either.
func TestATurnEndsTooEarly(t *testing.T) {
	r := computer(t, false)
	r.start()
	for i, one := range []struct{ does, said, needs string }{
		{"quill say Now I run the tests\nquill ends max_turn_requests", "Now I run the tests", "It reached the limit of steps for one turn."},
		{"quill ends max_tokens", "", "It reached the limit of what it can write in one turn."},
		{"quill ends refusal", "", "Its model refused to go on."},
		{"quill ends cancelled", "", "It ended its turn before it was done."},
		{"quill turns\nquill ends something", "turns", ""},
		{"quill ends end_turn", "", "It ended its turn and said nothing."},
		{"quill tool cloudready ask {\"text\":\"Which one?\"}", "Which one?", ""},
	} {
		r.mu.Lock()
		r.needs = nil
		r.mu.Unlock()
		said := len(r.Said())
		r.Say(one.does)
		fake.Eventually(t, "it is through", func() bool { return r.Listens() > i+1 && !r.busy() })
		var now []string
		r.mu.Lock()
		for _, n := range r.needs {
			if n != "-turn-failed" { // of the one before
				now = append(now, strings.TrimPrefix(n, "+turn-failed "))
			}
		}
		r.mu.Unlock()
		if got := strings.Join(now, ", "); got != one.needs {
			t.Errorf("%q: %q", one.does, got)
		}
		if got := strings.Join(r.Said()[said:], " "); !strings.Contains(got, one.said) || one.said == "" && got != "" {
			t.Errorf("%q: %q", one.does, got)
		}
	}
}

// It goes on by itself, with what the limit stopped. A message in between is a try too.
func TestAUsageLimit(t *testing.T) {
	r := computer(t, false)
	r.write("limit", "")
	r.runner.Again = 24 * time.Hour
	needs := func() string { r.mu.Lock(); defer r.mu.Unlock(); return strings.Join(r.needs, " ") }
	said := func(part string) int { return strings.Count(strings.Join(r.Said(), "\n"), part) }
	r.start()
	work := "quill limit " + r.home + "/limit\nquill say The first is done"
	r.Say(work)
	reached := "+usage-limit You have reached your usage limit.\nIt resets at 5pm. (request …)"
	fake.Eventually(t, "the person hears that", func() bool { return needs() == reached && !r.busy() })
	r.Say("quill say The second is done")
	turns := func() int {
		talks, _ := filepath.Glob(r.home + "/.quill/sessions/*")
		data, _ := os.ReadFile(talks[0])
		return strings.Count(string(data), "==== turn")
	}
	fake.Eventually(t, "it tries again", func() bool { return turns() == 2 && !r.busy() })
	if said("done") != 0 || needs() != reached {
		t.Fatal(r.Said(), needs())
	}
	os.Remove(r.home + "/limit")
	r.Say("quill say The third is done")
	all := r.answers("The third is done")
	if !strings.Contains(all, "The first is done") || !strings.Contains(all, "The second is done") || needs() != reached+" -usage-limit" {
		t.Error(all, needs())
	}
	// What it was told at the start came again, because nobody knows what it kept
	talks, _ := filepath.Glob(r.home + "/.quill/sessions/*")
	if data, _ := os.ReadFile(talks[0]); len(talks) != 1 || strings.Count(string(data), "What is new in the chat") != 3 {
		t.Errorf("%d %s", len(talks), data)
	}
	r.Say("quill turns")
	r.answers("4 turns")
}

func TestAUsageLimitEnds(t *testing.T) {
	r := computer(t, false)
	r.write("limit", "")
	r.runner.Again = 50 * time.Millisecond
	r.start()
	r.Say("quill limit " + r.home + "/limit\nquill say Done at last")
	fake.Eventually(t, "it tries again and again", func() bool { return strings.Count(r.logged(), "usage limit") > 2 })
	r.mu.Lock()
	needs := len(r.needs)
	r.mu.Unlock()
	if needs != 1 {
		t.Error(r.needs)
	}
	os.Remove(r.home + "/limit")
	r.answers("Done at last")
}

func TestWhatIsAUsageLimit(t *testing.T) {
	for text, is := range map[string]bool{
		"You have reached your usage limit": true, "Rate limit exceeded": true, "rate_limit_error": true, "AI_APICallError: 429": true, "You exceeded your current quota": true, "Insufficient balance": true,
		"RESOURCE_EXHAUSTED": true, "the context limit was exceeded": false, "maximum token limit is 200000": false, "the model is overloaded": false, "error 14290": false,
	} {
		if limit.MatchString(text) != is {
			t.Errorf("%s: %v", text, !is)
		}
	}
}

func TestWhyItDoesNotStart(t *testing.T) {
	other, err := exec.LookPath(map[bool]string{true: "whoami", false: "true"}[runtime.GOOS == "windows"])
	if err != nil {
		t.Fatal(err)
	}
	for name, one := range map[string]struct {
		how    func(r *try)
		boxed  bool
		reason protocol.Reason
	}{
		"no program":        {func(r *try) { r.job.Kind.Command[0] = r.home + "/nothing" }, false, protocol.NotInstalled},
		"nobody logged in":  {func(r *try) { os.Remove(r.home + "/.quill/login") }, false, protocol.NotLoggedIn},
		"no login folder":   {func(r *try) { os.RemoveAll(r.home + "/.quill") }, true, protocol.NotLoggedIn},
		"a link as a login": {func(r *try) { os.Rename(r.home+"/.quill", r.home+"/q"); os.Symlink("q", r.home+"/.quill") }, true, protocol.Other},
		"a script": {func(r *try) {
			r.write("s", "#!/bin/sh\nexec "+r.job.Kind.Command[0]+" acp")
			os.Chmod(r.home+"/s", 0o700)
			r.job.Kind.Command[0] = r.home + "/s"
		}, runtime.GOOS == "linux", map[bool]protocol.Reason{true: protocol.NoSandbox, false: protocol.NotInstalled}[runtime.GOOS == "linux"]},
		"another program": {func(r *try) { r.job.Kind.Command = []string{other} }, false, protocol.Crashed},
	} {
		t.Run(name, func(t *testing.T) {
			r := computer(t, one.boxed)
			if name == "a script" && runtime.GOOS != "linux" {
				t.Skip("this is only about a shell in the sandbox of Linux")
			}
			one.how(r)
			r.start()
			var failure *agents.Failure
			if err := r.ends(); !errors.As(err, &failure) || failure.Reason != one.reason {
				t.Error(err)
			}
		})
	}
}

func TestItGoesOnWithOtherSettings(t *testing.T) {
	r := computer(t, true)
	r.start()
	r.Say("quill say One")
	r.answers("One")
	r.stop()
	r.ends()
	r.Gone(t)
	r.job.Resume, r.job.Address = r.sessions[0], r.Address("SECONDKEY")
	r.start()
	r.Say("quill turns")
	r.answers("3 turns")
	data, _ := os.ReadFile(r.home + "/.quill/sessions/" + r.sessions[0])
	if !strings.Contains(string(data), "changed what agents may do on this computer") || strings.Contains(string(data), "Then call listen again") {
		t.Error(string(data))
	}
	r.stop()
	r.ends()
	r.Gone(t)
	// One that can't do that starts anew
	r.job.Kind.Command = append(r.job.Kind.Command, "--forgets")
	r.job.Address = r.Address("THIRDKEY")
	r.start()
	r.Say("quill turns")
	r.answers("1 turns")
}

func TestItAsksForPermission(t *testing.T) {
	r := computer(t, false)
	r.start()
	r.Say("quill may ls\nquill may git push origin main")
	got := r.answers("outcome")
	if !strings.Contains(got, `\"optionId\":\"yes\"`) || !strings.Contains(got, `\"optionId\":\"no\"`) || strings.Contains(got, "always") {
		t.Error(got)
	}
}

func TestCloudReadyForgetsTheChat(t *testing.T) {
	r := computer(t, false)
	r.start()
	r.Say("quill say One")
	r.answers("One")
	r.Forget()
	r.Say("quill say Two")
	r.answers("Two")
	if !slices.Equal(r.Clients, []string{"outpost", "outpost"}) || r.keys != 1 {
		t.Error(r.Clients, r.keys)
	}
	r.Down(true)
	time.Sleep(100 * time.Millisecond)
	r.Down(false)
	r.Say("quill say Three")
	r.answers("Three")
}

func (r *try) Helpers() []settings.Kind { return r.helpers }
func (r *try) Help(ctx context.Context, agent, prompt, folder string) (string, error) {
	return r.help(ctx, agent, prompt, folder)
}

func TestLaunchCommandFromPATH(t *testing.T) {
	both(t, func(t *testing.T, boxed bool) {
		r := computer(t, boxed)
		program := r.job.Kind.Command[0]
		t.Setenv("PATH", filepath.Dir(program)+string(os.PathListSeparator)+os.Getenv("PATH"))
		r.job.Kind.Command[0] = "quill"
		if err := Look(r.job.Kind); err != nil {
			t.Fatal(err)
		}
		r.start()
		r.Say("quill say Started from PATH")
		r.answers(`reply {"text":"Started from PATH"}`)
		r.stop()
		r.ends()
		if r.job.Kind.Command[0] != "quill" {
			t.Fatal("launch changed saved command")
		}
	})
}

func TestRefreshCachedToolsBetweenTurns(t *testing.T) {
	r := computer(t, false)
	r.ReleaseTools("cron", false)
	r.start()
	r.Say("quill cached before")
	if strings.Contains(r.answers("before"), "retry") {
		t.Fatal("unexpected one-time fields")
	}
	r.ReleaseTools("once", true)
	r.Say("quill cached after\nquill turns")
	got := r.answers("after")
	for _, field := range []string{"propose_schedule", "once", "at", "retry", "resume", "2 turns"} {
		if !strings.Contains(got, field) {
			t.Fatal(got)
		}
	}
	r.Say("quill turns")
	r.answers("3 turns")
	if strings.Count(strings.Join(r.Said(), "\n"), "after") != 1 {
		t.Fatal(r.Said())
	}
}

// The message that came with the news of other tools waits for an agent that knows them, also when its session is gone.
func TestOtherToolsAndNoSession(t *testing.T) {
	r := computer(t, false)
	r.ReleaseTools("cron", false)
	r.start()
	r.Say("quill cached before")
	r.answers("before")
	os.RemoveAll(filepath.Join(r.home, ".quill", "sessions"))
	r.ReleaseTools("once", false)
	r.Say("quill cached after\nquill turns")
	if got := r.answers("after"); !strings.Contains(got, "retry") || !strings.Contains(got, "1 turns") {
		t.Error(got)
	}
	talks, _ := filepath.Glob(r.home + "/.quill/sessions/*")
	if len(talks) != 1 {
		t.Fatal(talks)
	}
	if data, _ := os.ReadFile(talks[0]); !strings.Contains(string(data), "# Where you are") {
		t.Error("it wasn't told where it is:", string(data))
	}
}
