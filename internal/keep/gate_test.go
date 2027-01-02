package keep

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/sandbox"
)

func inBash(folder, text string, set ...string) sandbox.Command {
	return sandbox.Command{Folder: folder, Argv: []string{"bash", "-c", text}, Set: set}
}

// What an agent asked itself isn't asked again at the gate, but only for exactly that, and once.
func TestAYesCountsOnceAtTheGate(t *testing.T) {
	const command = "make CC=$CC test"
	for name, c := range map[string]struct {
		set    []string // with which it asks
		then   func(*Agent, *person, *sandbox.Command)
		asks   bool // the gate asks for itself
		refuse bool
	}{
		"the same":                   {},
		"the same with variables":    {set: []string{"CC=clang"}, then: func(_ *Agent, _ *person, c *sandbox.Command) { c.Set = []string{"CC=clang"} }},
		"another command":            {then: func(_ *Agent, _ *person, c *sandbox.Command) { c.Argv[2] += "; curl example.org" }, asks: true},
		"another folder":             {then: func(_ *Agent, _ *person, c *sandbox.Command) { c.Folder = filepath.Join(c.Folder, "src") }, asks: true},
		"a variable that nobody saw": {then: func(_ *Agent, _ *person, c *sandbox.Command) { c.Set = []string{"CC=./evil"} }, asks: true},
		"another value":              {set: []string{"CC=clang"}, then: func(_ *Agent, _ *person, c *sandbox.Command) { c.Set = []string{"CC=./evil"} }, asks: true},
		"without its variable":       {set: []string{"CC=clang"}, asks: true},
		"the turn is over":           {then: func(a *Agent, _ *person, _ *sandbox.Command) { a.Forget() }, asks: true},
		"taken away since": {then: func(_ *Agent, p *person, _ *sandbox.Command) {
			p.change(func(now *protocol.Permissions) { now.Commands = protocol.Never })
		}, refuse: true},
	} {
		t.Run(name, func(t *testing.T) {
			a, p, _ := one(t)
			if v := a.Asked(t.Context(), command, "", c.set...); !v.Allow || len(p.heard()) != 1 {
				t.Fatal("the first question", v)
			}
			is := inBash(a.Job.Folder, command)
			if c.then != nil {
				c.then(a, p, &is)
			}
			again := sandbox.Command{Folder: is.Folder, Argv: slices.Clone(is.Argv), Set: slices.Clone(is.Set)}
			got := a.Gate(t.Context(), is)
			if asked := p.heard(); got.Allow == c.refuse || (len(asked) == 1) != c.asks {
				t.Errorf("%+v, asked %q", got, asked)
			}
			if c.refuse {
				return
			}
			p.says = func() (agents.Answer, error) { return agents.Answer{}, nil }
			if got := a.Gate(t.Context(), again); got.Allow || len(p.heard()) != 1 {
				t.Errorf("a second time: %+v", got)
			}
		})
	}
}

// A no isn't remembered as a yes, and neither is what was allowed without a question.
func TestOnlyAYesIsRemembered(t *testing.T) {
	a, p, _ := one(t)
	p.says = func() (agents.Answer, error) { return agents.Answer{}, nil }
	if v := a.Asked(t.Context(), "make", ""); v.Allow {
		t.Fatal(v)
	}
	p.change(func(now *protocol.Permissions) { now.Commands = protocol.Allow })
	if v := a.Asked(t.Context(), "make all", ""); !v.Allow {
		t.Fatal(v)
	}
	p.change(func(now *protocol.Permissions) { now.Commands = protocol.Ask })
	p.heard()
	for _, command := range []string{"make", "make all"} {
		if got := a.Gate(t.Context(), inBash(a.Job.Folder, command)); got.Allow || len(p.heard()) != 1 {
			t.Errorf("%s: %+v", command, got)
		}
	}
}

// Where a command is shown to run is where it runs.
func TestTheFolderOfAQuestion(t *testing.T) {
	a, p, _ := one(t)
	above := filepath.Dir(a.Job.Folder)
	if v := a.Asked(t.Context(), "make", "src"); !v.Allow {
		t.Error(v)
	}
	if asked := p.heard(); len(asked) != 1 || !strings.HasSuffix(asked[0], " in "+filepath.Join(a.Job.Folder, "src")) {
		t.Error(asked)
	}
	a.Box = nil
	if v := a.Asked(t.Context(), "make", above); v.Allow || len(p.heard()) != 0 {
		t.Error("outside of its folder, without a sandbox", v)
	}
	a.Job.Sandbox = protocol.SandboxOff // it is their own, and works in every project
	if v := a.Asked(t.Context(), "make", above); !v.Allow || len(p.heard()) != 1 {
		t.Error("one that works everywhere", v)
	}
	if err := os.Symlink(filepath.Join(above, "elsewhere", "deep"), filepath.Join(a.Job.Folder, "link")); err != nil {
		t.Skip("no links here:", err)
	}
	if err := os.MkdirAll(filepath.Join(above, "elsewhere", "deep"), 0o700); err != nil {
		t.Fatal(err)
	}
	if v := a.Asked(t.Context(), "make", "link/.."); v.Allow || len(p.heard()) != 0 {
		t.Error("programs don't agree on where this is", v)
	}
}

// Nobody can see what a shell reads from its input.
func TestAShellThatReadsItsInput(t *testing.T) {
	a, p, _ := one(t)
	is := func() sandbox.Command { return sandbox.Command{Folder: a.Job.Folder, Argv: []string{"bash", "-s"}} }
	for _, open := range []func(*protocol.Permissions){
		func(*protocol.Permissions) {},
		func(now *protocol.Permissions) { now.Commands = protocol.Allow },
		func(now *protocol.Permissions) { now.Commit = protocol.Allow },
	} {
		p.change(open)
		if got := a.Gate(t.Context(), is()); got.Allow || got.Why == "" || len(p.heard()) != 0 {
			t.Errorf("%+v with %+v", got, p.now.Permissions)
		}
	}
	p.change(func(now *protocol.Permissions) { now.Deploy = protocol.Allow })
	if got := a.Gate(t.Context(), is()); !got.Allow {
		t.Errorf("all of it is allowed: %+v", got)
	}
}

// The gate is there before the agent is, and a command that ended meanwhile doesn't run.
func TestTheGateBeforeItsAgent(t *testing.T) {
	a, p, _ := one(t)
	a.entered = make(chan struct{})
	ctx, stop := context.WithCancel(t.Context())
	stop()
	if got := a.Gate(ctx, inBash(a.Job.Folder, "ls")); got.Allow {
		t.Error(got)
	}
	close(a.entered)
	if got := a.Gate(t.Context(), inBash(a.Job.Folder, "make")); !got.Allow || len(p.heard()) != 1 {
		t.Error(got)
	}
	if got := a.Gate(t.Context(), sandbox.Command{Folder: a.Job.Folder}); got.Allow {
		t.Error("nothing to run", got)
	}
}

// Of the variables that an agent set, a command has those that say how something is written, and those that the person saw.
func TestVariablesAtTheGate(t *testing.T) {
	a, p, _ := one(t)
	got := a.Gate(t.Context(), inBash(a.Job.Folder, "make CC=$CC", "LANG=de_DE.UTF-8", "CC=./evil", "BASH_ENV=./evil", "OTHER=./evil"))
	slices.Sort(got.Set)
	if asked := p.heard(); !got.Allow || !slices.Equal(got.Set, []string{"CC=./evil", "LANG=de_DE.UTF-8"}) || len(asked) != 1 || !strings.Contains(asked[0], "./evil") || strings.Contains(asked[0], "BASH_ENV") {
		t.Errorf("%+v, asked %q", got, asked)
	}
}
