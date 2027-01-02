package control_test

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/ask"
	"github.com/oknormal/cloudready-outpost/internal/control"
	"github.com/oknormal/cloudready-outpost/internal/fake"
	"github.com/oknormal/cloudready-outpost/internal/memory"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

// limited is a computer with 64 GB, where all agents can have 46 GB and each 16 GB. Everything is allowed that the settings can allow.
func limited(t *testing.T) (r *trial, free *atomic.Int64) {
	free = new(atomic.Int64)
	free.Store(40 * memory.GB)
	r = &trial{memory: memory.New("", func() (int64, int64, error) { return 64 * memory.GB, 64*memory.GB - free.Load(), nil })}
	r.set(t, func(s *settings.Settings) {
		for _, one := range []*protocol.Permission{&s.Permissions.NewChat, &s.Permissions.Commands, &s.Permissions.PullRequest, &s.Permissions.PushMain} {
			*one = protocol.Allow
		}
	})
	r.server.Connected(1)
	return r, free
}

type heard struct {
	said string
	err  error
}

// wantsMemory has an agent ask for so many GB.
func wantsMemory(a *fake.Agent, ctx context.Context, gb int64) chan heard {
	got := make(chan heard, 1)
	go func() {
		said, err := a.Host.(agents.Remembering).MoreMemory(ctx, gb*memory.GB, "Six browsers at once")
		got <- heard{said, err}
	}()
	return got
}

func (r *trial) memoryQuestion() (y control.Yours) {
	r.t.Helper()
	fake.Eventually(r.t, "the question", func() bool {
		for _, a := range r.Look().Agents {
			if len(a.Yours) > 0 {
				y = a.Yours[0]
				return true
			}
		}
		return false
	})
	return y
}

func TestOnlyThePersonHereAllowsMoreMemory(t *testing.T) {
	r, _ := limited(t)
	r.server.Send(start(1))
	a := r.runner.Agent(t, 1)
	r.server.Send(start(2))
	r.runner.Agent(t, 2)
	got := wantsMemory(a, t.Context(), 24)
	y := r.memoryQuestion() // although everything is allowed
	fake.Eventually(t, "it is on the desktop", func() bool { return r.person.Open() == 1 })
	want := ask.Question{Listed: true, ID: y.Request, Exact: true, Title: "Let an agent use up to 24 GB of memory?", Yes: "Allow", No: "Don’t allow",
		Text: "“Why?”: Shop, in " + filepath.Join("~", "shop") + ".\nIts limit is 16 GB now, and it uses 0 MB. It asks for 24 GB, until it ends.\nFree on this computer: 40 GB. All agents together can use 46 GB.\nThe reason is in the words of the agent.\n> Six browsers at once"}
	if shown := r.person.Asked()[0]; shown != want {
		t.Errorf("%+v", shown)
	}

	// CloudReady doesn't hear of it, and nothing that it says is an answer. Neither is another call of the agent, or another question
	r.server.Send(protocol.Answer{Request: y.Request, Allow: true})
	again := wantsMemory(a, t.Context(), 40)
	other, allowed := r.wants(a, t.Context(), protocol.AskedPushMain, "git push origin main")
	r.server.Send(protocol.Answer{Request: other.Request, Allow: true})
	<-allowed
	for _, m := range r.server.Got() {
		if q, is := m.(protocol.AskPerson); is && q.Request != other.Request {
			t.Errorf("CloudReady got %+v", q)
		}
	}
	select {
	case said := <-got:
		t.Fatalf("somebody else answered: %+v", said)
	case <-time.After(50 * time.Millisecond):
	}
	if limit := r.memory.Now("start_1").Limit; limit != 16*memory.GB {
		t.Fatalf("it has %s", memory.Text(limit))
	}

	r.person.Answers <- ask.Yes
	if said := <-got; said.err != nil || !strings.Contains(said.said, "24 GB") {
		t.Errorf("%+v", said)
	}
	if said := <-again; said.err != nil || !strings.Contains(said.said, "24 GB") { // what the person saw counts
		t.Errorf("%+v", said)
	}
	if one, two := r.memory.Now("start_1").Limit, r.memory.Now("start_2").Limit; one != 24*memory.GB || two != 16*memory.GB {
		t.Errorf("%s and %s", memory.Text(one), memory.Text(two))
	}
	if r.Answer(y.Request, true) {
		t.Error("it counts twice")
	}
	a.End(nil)
	fake.Eventually(t, "it only counts until the end", func() bool { return r.memory.Now("start_1").Limit == 16*memory.GB })
}

func TestNoMoreMemory(t *testing.T) {
	r, _ := limited(t)
	r.server.Send(start(1))
	a := r.runner.Agent(t, 1)
	// Nobody is asked about what can't be
	for gb, why := range map[int64]string{10: "already", 60: "46 GB at most"} {
		if said := <-wantsMemory(a, t.Context(), gb); said.err == nil || !strings.Contains(said.err.Error(), why) {
			t.Errorf("%d GB: %+v", gb, said)
		}
	}
	// The question stays when the agent doesn't wait
	ctx, stop := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer stop()
	if said := <-wantsMemory(a, ctx, 24); !errors.Is(said.err, context.DeadlineExceeded) {
		t.Errorf("%+v", said)
	}
	y := r.memoryQuestion()
	got := wantsMemory(a, t.Context(), 24)
	if len(r.person.Asked()) > 1 {
		t.Error("the person was asked twice")
	}
	if !r.Answer(y.Request, false) {
		t.Error("it wasn't there")
	}
	if said := <-got; said.err == nil || !strings.Contains(said.err.Error(), "said no") {
		t.Errorf("%+v", said)
	}
	if said := <-wantsMemory(a, t.Context(), 20); said.err == nil || !strings.Contains(said.err.Error(), "don't ask again now") {
		t.Errorf("%+v", said)
	}
	if limit := r.memory.Now("start_1").Limit; limit != 16*memory.GB {
		t.Error(memory.Text(limit))
	}
}

func TestTheQuestionGoesWithTheAgent(t *testing.T) {
	r, _ := limited(t)
	r.server.Send(start(1))
	a := r.runner.Agent(t, 1)
	got := wantsMemory(a, t.Context(), 24)
	y := r.memoryQuestion()
	a.End(nil)
	if said := <-got; said.err == nil {
		t.Errorf("%+v", said)
	}
	fake.Eventually(t, "the question is gone", func() bool { return r.person.Open() == 0 })
	if r.Answer(y.Request, true) {
		t.Error("it still counts")
	}
}

func TestAStartWaitsForMemory(t *testing.T) {
	r, free := limited(t)
	free.Store(memory.GB)
	r.server.Send(start(1))
	fake.Eventually(t, "it says why", func() bool {
		all := r.Look().Agents
		return len(all) == 1 && all[0].Waits == memory.WaitsForComputer && all[0].State == protocol.Starting
	})
	r.states("start_1", "starting")
	free.Store(30 * memory.GB)
	r.states("start_1", "starting running")
	if r.Look().Agents[0].Waits != "" {
		t.Error("it still says that it waits")
	}
	// One that waits can be stopped
	free.Store(memory.GB)
	r.server.Send(start(2))
	fake.Eventually(t, "the second one waits", func() bool {
		all := r.Look().Agents
		return len(all) == 2 && (all[0].Waits != "" || all[1].Waits != "")
	})
	r.StopAgent("start_2")
	fake.Eventually(t, "it is gone", func() bool { return len(r.Look().Agents) == 1 })
}

func TestTheMemoryLimitCountsAtOnce(t *testing.T) {
	r, _ := limited(t)
	if err := r.SetMemoryLimit("24", "in a test"); err != nil {
		t.Fatal(err)
	}
	if m := r.Look().Memory; m.All != 24*memory.GB || m.Each != 12*memory.GB || m.Fixed {
		t.Errorf("%+v", m)
	}
	if r.SetMemoryLimit("1 KB", "in a test") == nil {
		t.Error("that can be set")
	}
	r.SetMemoryLimit("off", "in a test")
	if r.Look().Memory.On() {
		t.Error("it isn't off")
	}
	if !strings.Contains(r.log(), "Changed the settings: the memory limit is 24, in a test") {
		t.Error("it isn't in the log")
	}
	r.server.Send(start(1))
	a := r.runner.Agent(t, 1)
	if said := <-wantsMemory(a, t.Context(), 24); said.err == nil || !strings.Contains(said.err.Error(), "no memory limit") {
		t.Errorf("%+v", said)
	}
}
