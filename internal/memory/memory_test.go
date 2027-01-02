package memory

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestTheLimitFitsTheComputer(t *testing.T) {
	for total, want := range map[int64]Limits{
		4:   {2 * GB, 1536 * MB},
		8:   {4 * GB, 3 * GB},
		16:  {10 * GB, 5 * GB},
		32:  {22 * GB, 11 * GB},
		64:  {46 * GB, 16 * GB},
		128: {108 * GB, 16 * GB},
	} {
		if got := Of(Usual(total * GB)); got != want {
			t.Errorf("with %d GB: %s and %s", total, Text(got.All), Text(got.Each))
		}
		// What a system says is a bit less than what was bought
		if got := Usual(total*GB - 600*MB); got > total*GB*9/10 || got < total*GB/4 {
			t.Errorf("with nearly %d GB: %s", total, Text(got))
		}
	}
	if got := Of(600 * MB); got.Each != 450*MB {
		t.Errorf("%s", Text(got.Each))
	}
}

func TestSizes(t *testing.T) {
	for text, want := range map[string]int64{"24": 24 * GB, "24 GB": 24 * GB, " 24gb ": 24 * GB, "800 MB": 800 * MB} {
		if got, err := Size(text); err != nil || got != want {
			t.Errorf("%q: %d %v", text, got, err)
		}
	}
	for _, text := range []string{"", "0", "-3", "1.5", "much", "24 TB", "99999999999", "GB"} {
		if got, err := Size(text); err == nil {
			t.Errorf("%q: %d", text, got)
		}
	}
	for want, bytes := range map[string]int64{"0 MB": 0, "512 MB": 512 * MB, "1 GB": GB, "15.6 GB": 15*GB + 614*MB, "24 GB": 24 * GB} {
		if got := Text(bytes); got != want {
			t.Errorf("%s: %s", want, got)
		}
	}
}

// A command can have a password in it, so only what it is gets out.
func TestHowACommandIsCalled(t *testing.T) {
	for want, command := range map[string][]string{
		"node vitest.mjs": {"/usr/bin/node", "/home/sam/shop/node_modules/vitest/vitest.mjs", "--token=secret"},
		"node":            {"node", "--max-old-space-size=9000", "x"},
		"bash":            {"bash", "-c", "TOKEN=secret make"},
		"cargo":           {"/home/sam/.cargo/bin/cargo", "secret"},
		"python3":         {"python3", "a b=secret"},
		"claude":          {"claude --resume secret"},
		"fallback":        {""},
	} {
		if got := called("fallback", command); got != want {
			t.Errorf("%q: %q", command, got)
		}
	}
	if got := called(strings.Repeat("ü", 99)+"\u202e", nil); got != strings.Repeat("ü", 60) {
		t.Error(got)
	}
}

func TestWhatIsSaidAfterwards(t *testing.T) {
	k := Kill{What: "node vitest.mjs", Limit: 16 * GB, Why: Own}
	if got := k.ForPeople(true); got != "Ended “node vitest.mjs”, because its agent reached its memory limit of 16 GB" {
		t.Error(got)
	}
	if got := k.ForPeople(false); got != "Ended a command, because its agent reached its memory limit of 16 GB" {
		t.Error(got)
	}
	if got := k.ForAgent(true); !strings.Contains(got, "“node vitest.mjs”") || !strings.Contains(got, "16 GB") || !strings.Contains(got, Tool) || !strings.Contains(got, "The person decides") {
		t.Error(got)
	}
	// More wouldn't help then
	k.Why = All
	if got := k.ForAgent(true); strings.Contains(got, Tool) {
		t.Error(got)
	}
	k.Why = Own
	if got := k.ForAgent(false); strings.Contains(got, Tool) {
		t.Error(got)
	}
	if got := (Kill{Why: Computer, Agent: true}).ForPeople(false); got != "Ended the agent itself, because this computer had nearly no memory left" {
		t.Error(got)
	}
}

func TestTheAgentIsNeverTheLargestCommand(t *testing.T) {
	all := withAgent([]process{{pid: 1, between: true, part: true}, {pid: 2, parent: 1, use: 900 * MB}, {pid: 3, parent: 2, use: 100 * MB, name: "small"}, {pid: 4, parent: 2, use: 300 * MB, name: "large"}})
	if p, found := largest(all); !found || p.name != "large" {
		t.Errorf("%+v", p)
	}
	if p, found := largest(all[:2]); found {
		t.Errorf("%+v", p)
	}
	if p, found := largest([]process{{use: 10 * MB}}); found {
		t.Errorf("nothing is won with %+v", p)
	}
}

func TestTheTreeOfAProcess(t *testing.T) {
	parents := map[int]int{1: 0, 10: 1, 11: 10, 12: 11, 20: 1}
	if got := tree(10, parents); len(got) != 3 {
		t.Error(got)
	}
	if got := tree(99, parents); got != nil {
		t.Error(got)
	}
	tree(5, map[int]int{5: 6, 6: 5}) // ends, also with a circle
}

func TestWithoutAGuardNothingIsHeld(t *testing.T) {
	var g *Guard
	g.Open(nil, nil)
	g.Set(Of(GB))
	g.Run(t.Context())
	if err := g.Wait(t.Context(), func(Waits) { t.Error("it waits") }); err != nil {
		t.Error(err)
	}
	p := g.Enter("a")
	p.Into(nil)
	p.Started(nil)
	p.Left()
	g.Forget("a")
	if p.News() != nil || g.Has(1) || g.Now("a").On() || g.State().On() {
		t.Error("it knows something")
	}
}

// computer is one with so much memory, of which so much is free.
func computer(total int64) (*Guard, *atomic.Int64) {
	free := new(atomic.Int64)
	free.Store(total)
	g := New("", func() (int64, int64, error) { return total, total - free.Load(), nil })
	g.every = 5 * time.Millisecond
	g.Open(func(string, ...any) {}, nil)
	g.Set(Of(Usual(total)))
	return g, free
}

func TestANewAgentWaitsWhileMemoryIsLow(t *testing.T) {
	g, free := computer(32 * GB)
	free.Store(2 * GB)
	said, in := make(chan Waits, 9), make(chan error, 1)
	go func() { in <- g.Wait(t.Context(), func(why Waits) { said <- why }) }()
	if why := <-said; why != WaitsForComputer {
		t.Error(why)
	}
	select {
	case <-in:
		t.Fatal("it didn't wait")
	case <-time.After(50 * time.Millisecond):
	}
	free.Store(20 * GB)
	if err := <-in; err != nil {
		t.Error(err)
	}
	if why := <-said; why != "" {
		t.Error(why)
	}
	// One that is stopped doesn't wait any more, and lets the next one in
	free.Store(0)
	ctx, stop := context.WithCancel(t.Context())
	go func() { in <- g.Wait(ctx, func(why Waits) { said <- why }) }()
	<-said
	stop()
	if err := <-in; err == nil {
		t.Error("it started after it was stopped")
	}
	free.Store(20 * GB)
	if err := g.Wait(t.Context(), func(Waits) {}); err != nil {
		t.Error(err)
	}
}

// After a restart many agents come back at once, when none of them uses anything yet.
func TestManyAgentsComeBackOneAfterAnother(t *testing.T) {
	g, free := computer(32 * GB)
	free.Store(6*GB + 100*MB) // 2 GB have to stay free, and each new one counts with 1 GB
	var in, waits atomic.Int32
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	for range 10 {
		go func() {
			if g.Wait(ctx, func(why Waits) {
				if why != "" {
					waits.Add(1)
				}
			}) == nil {
				in.Add(1)
			}
		}()
	}
	time.Sleep(200 * time.Millisecond)
	if in.Load() != 4 || waits.Load() != 6 {
		t.Errorf("%d came in, and %d wait", in.Load(), waits.Load())
	}
	g.mu.Lock()
	for i := range g.starts {
		g.starts[i] = g.starts[i].Add(-settles) // now it is known what they use, and it was nothing
	}
	g.mu.Unlock()
	time.Sleep(200 * time.Millisecond)
	if in.Load() != 8 {
		t.Errorf("%d came in", in.Load())
	}
}

func TestANewAgentWaitsForTheOthers(t *testing.T) {
	g, _ := computer(32 * GB)
	g.Enter("a")
	g.mu.Lock()
	g.groups["a"].use = 21*GB + 500*MB
	g.mu.Unlock()
	if why := g.full(); why != WaitsForAgents {
		t.Error(why)
	}
	g.Set(Limits{})
	if why := g.full(); why != "" {
		t.Errorf("without a limit: %s", why)
	}
}

func TestWhatOneAgentCanHaveAtMost(t *testing.T) {
	g, _ := computer(64 * GB)
	g.Enter("a")
	g.Enter("b")
	g.Enter("c")
	g.mu.Lock()
	g.groups["b"].use = 10 * GB
	g.mu.Unlock()
	now := g.Now("a")
	if now.Limit != 16*GB || now.Most != 35*GB { // the third one needs 1 GB to go on
		t.Errorf("%+v", now)
	}
	g.Raise("a", 30*GB)
	if g.Now("a").Limit != 30*GB || g.Now("b").Limit != 16*GB {
		t.Error("it counts for another one")
	}
	g.Set(Of(20 * GB)) // the limit of all is always above that
	if got := g.Now("a").Limit; got != 20*GB {
		t.Error(Text(got))
	}
	g.Forget("a")
	if got := g.Now("a").Limit; got != 10*GB {
		t.Errorf("it stays after the end: %s", Text(got))
	}
}
