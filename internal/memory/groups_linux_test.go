package memory

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// The test is also the keeper, an agent, and a command that uses memory. Nothing here uses more than some 100 MB.
func TestMain(m *testing.M) {
	Hook()
	if len(os.Args) > 2 {
		switch os.Args[1] {
		case "eats":
			mb, _ := strconv.Atoi(os.Args[2])
			eat(mb)
			time.Sleep(time.Minute)
			return
		case "agent": // it uses memory itself, and runs a command for each line that it reads
			mb, _ := strconv.Atoi(os.Args[2])
			own := eat(mb)
			fmt.Println("ready")
			in := bufio.NewScanner(os.Stdin)
			for in.Scan() {
				cmd := exec.Command("/proc/self/exe", "eats", in.Text())
				cmd.Args[0] = "/opt/tests/run-tests"
				fmt.Println(cmd.Run())
			}
			_ = own[0]
			return
		}
	}
	os.Exit(m.Run())
}

func eat(mb int) (all [][]byte) {
	for range mb / 4 {
		part := make([]byte, 4<<20)
		for i := 0; i < len(part); i += 4096 {
			part[i] = 1
		}
		all = append(all, part)
		time.Sleep(20 * time.Millisecond)
	}
	return all
}

type agent struct {
	*testing.T
	place *Place
	cmd   *exec.Cmd
	in    io.Writer
	out   *bufio.Scanner
}

func runsAgent(t *testing.T, g *Guard, key, program string, mb int) *agent {
	t.Helper()
	a := &agent{T: t, place: g.Enter(key), cmd: exec.Command(program, "agent", strconv.Itoa(mb))}
	a.cmd.Env = append(os.Environ(), "GOGC=off")
	in, hers, _ := os.Pipe()
	mine, out, _ := os.Pipe()
	a.cmd.Stdin, a.cmd.Stdout, a.in, a.out = in, out, hers, bufio.NewScanner(mine)
	a.place.Into(a.cmd)
	err := a.cmd.Start()
	a.place.Started(a.cmd)
	if err != nil {
		t.Fatal(err)
	}
	in.Close()
	out.Close()
	t.Cleanup(func() { a.cmd.Process.Kill(); a.cmd.Wait(); a.place.Left() })
	if got := a.hears(); got != "ready" {
		t.Fatal(got)
	}
	return a
}

func (a *agent) hears() string { a.out.Scan(); return a.out.Text() }

func (a *agent) alive() bool { return a.cmd.Process.Signal(syscall.Signal(0)) == nil }

// held makes a guard for which agents are another program than this one, as they are for Outpost.
func held(t *testing.T, real bool) (g *Guard, program string, kills chan Kill) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	program = filepath.Join(t.TempDir(), "agent")
	data, _ := os.ReadFile(self)
	if err := os.WriteFile(program, data, 0o700); err != nil {
		t.Fatal(err)
	}
	kills = make(chan Kill, 9)
	if !real {
		self = ""
	}
	g = New(self, func() (int64, int64, error) { return 8 * GB, 2 * GB, nil })
	g.every = 50 * time.Millisecond
	g.Open(t.Logf, func(k Kill) { kills <- k })
	if real && !g.State().Fixed {
		why := g.State().Lacks
		if os.Getenv("OUTPOST_TEST_REQUIRE") != "" {
			t.Fatal(why)
		}
		t.Skip(why)
	}
	over := make(chan struct{})
	go func() { defer close(over); g.Run(t.Context()) }()
	t.Cleanup(func() { <-over })
	return g, program, kills
}

func next(t *testing.T, kills chan Kill) Kill {
	t.Helper()
	select {
	case k := <-kills:
		t.Log(k.ForPeople(true))
		return k
	case <-time.After(10 * time.Second):
		t.Fatal("nobody heard of it")
		return Kill{}
	}
}

func TestTheKernelEndsTheCommandAndNotTheAgent(t *testing.T) {
	g, program, kills := held(t, true)
	g.Set(Limits{All: 600 * MB, Each: 200 * MB})
	a, b := runsAgent(t, g, "a", program, 110), runsAgent(t, g, "b", program, 20)
	fmt.Fprintln(a.in, 400) // dies with less than the agent has itself
	if got := a.hears(); got != "signal: killed" {
		t.Fatal(got)
	}
	if k := next(t, kills); k.Key != "a" || k.Why != Own || k.Limit != 200*MB || k.Agent || k.What != "run-tests" {
		t.Errorf("%+v", k)
	}
	if said := <-a.place.News(); !strings.Contains(said, "“run-tests”") || !strings.Contains(said, "200 MB") || !strings.Contains(said, Tool) {
		t.Error(said)
	}
	if !a.alive() || !b.alive() {
		t.Fatal("an agent is gone")
	}
	select {
	case said := <-b.place.News():
		t.Errorf("the other one heard: %s", said)
	default:
	}
	// It counts at once when the person allows more
	g.Raise("a", 300*MB)
	fmt.Fprintln(a.in, 100)
	time.Sleep(1500 * time.Millisecond)
	if use := g.Now("a").Use; use < 200*MB || use > 300*MB || len(kills) > 0 {
		t.Errorf("it uses %s, and %d were ended", Text(use), len(kills))
	}
	if !g.Has(a.cmd.Process.Pid) || g.Has(os.Getpid()) {
		t.Error("it doesn't know who is an agent")
	}
	dir := g.groups["a"].dir.dir
	a.place.Left()
	for range 100 {
		if _, err := os.Stat(dir); err != nil {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if _, err := os.Stat(dir); err == nil {
		t.Error("its group is still there")
	}
}

func TestAllAgentsTogetherHaveALimit(t *testing.T) {
	g, program, kills := held(t, true)
	g.Set(Limits{All: 300 * MB, Each: 250 * MB})
	a, b := runsAgent(t, g, "a", program, 20), runsAgent(t, g, "b", program, 20)
	fmt.Fprintln(a.in, 160)
	fmt.Fprintln(b.in, 160)
	if k := next(t, kills); k.Why != All || k.Limit != 300*MB || k.Agent {
		t.Errorf("%+v", k)
	}
	if !a.alive() || !b.alive() {
		t.Error("an agent is gone")
	}
}

// Nothing is left of the agents when Outpost is gone, however that came.
func TestTheGroupEndsWithOutpost(t *testing.T) {
	g, program, _ := held(t, true)
	a := runsAgent(t, g, "a", program, 4)
	dir := g.control.dir
	g.control.stdin.Close()
	if err := a.cmd.Wait(); err == nil || err.Error() != "signal: killed" {
		t.Error(err)
	}
	<-g.control.over
	for range 100 {
		if _, err := os.Stat(dir); err != nil {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if _, err := os.Stat(dir); err == nil {
		t.Error("the group is still there")
	}
	// The next agent has a new one
	runsAgent(t, g, "b", program, 4)
	if !g.State().Fixed || g.groups["b"].dir == nil {
		t.Error("the next one has no limit")
	}
}

func TestOutpostWatchesWithoutTheKernel(t *testing.T) {
	g, program, kills := held(t, false)
	if s := g.State(); s.Fixed || s.Lacks == "" {
		t.Fatalf("%+v", s)
	}
	g.Set(Limits{All: 600 * MB, Each: 250 * MB})
	a := runsAgent(t, g, "a", program, 110)
	fmt.Fprintln(a.in, 400)
	if got := a.hears(); got != "signal: killed" {
		t.Fatal(got)
	}
	if k := next(t, kills); k.Why != Own || k.What != "run-tests" || !a.alive() {
		t.Errorf("%+v", k)
	}
}
