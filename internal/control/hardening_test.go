package control_test

import (
	"strings"
	"testing"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/fake"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

func asksFrom(server *fake.Server, startID string) []protocol.AskPerson {
	var out []protocol.AskPerson
	for _, m := range server.Got() {
		if q, ok := m.(protocol.AskPerson); ok && q.Start == startID {
			out = append(out, q)
		}
	}
	return out
}

// TestControlReconnectStormPreservesRunningAgentsAndReplaysAsks verifies that
// rapid server drops/reconnects do not kill running agents, panic, or lose
// pending asks.
func TestControlReconnectStormPreservesRunningAgentsAndReplaysAsks(t *testing.T) {
	r := set(t, nil)
	r.server.Connected(1)

	r.server.Send(start(1))
	a := r.runner.Agent(t, 1)
	r.states("start_1", "starting running")

	// Raise a pending permission question while the connection storms.
	askDone := make(chan agents.Answer, 1)
	go func() {
		ans, _ := a.Host.Ask(a.Ctx, protocol.AskedDeploy, "deploy prod", r.folder)
		askDone <- ans
	}()
	fake.Eventually(t, "initial ask sent", func() bool { return len(asksFrom(r.server, "start_1")) >= 1 })

	for conn := 2; conn <= 8; conn++ {
		r.server.Drop()
		r.server.Connected(conn)
	}

	// Answer the replayed ask after the storm and confirm the agent receives it.
	fake.Eventually(t, "ask replayed after storm", func() bool { return len(asksFrom(r.server, "start_1")) >= 2 })
	asks := asksFrom(r.server, "start_1")
	reqID := asks[len(asks)-1].Request
	r.server.Send(protocol.Answer{Request: reqID, Allow: true})
	select {
	case ans := <-askDone:
		if !ans.Allow {
			t.Fatal("expected Allow=true after reconnect storm")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("ask did not complete after reconnect storm")
	}

	// Agent must still be running cleanly and stop cleanly.
	r.server.Send(protocol.Stop{Start: "start_1"})
	r.states("start_1", "starting running stopped")
}

// TestControlOutOfOrderAndDuplicateEvents verifies resilience against
// out-of-order Stop/Start, duplicate Start/Stop/Interrupt/Notify/Key/Answer,
// and pause/resume Products transitions.
func TestControlOutOfOrderAndDuplicateEvents(t *testing.T) {
	r := set(t, func(s *settings.Settings) {
		s.Permissions.NewChat = protocol.Ask
	})
	r.server.Connected(1)

	// 1. Stop arriving BEFORE any Start for that ID reports stopped without crashing.
	r.server.Send(protocol.Stop{Start: "start_unknown"})
	r.states("start_unknown", "stopped")

	// 2. Interrupt, Notify, Key, Answer, Choose for unknown/non-existent starts are ignored safely.
	r.server.Send(protocol.Interrupt{Start: "start_unknown"})
	r.server.Send(protocol.Notify{Start: "start_unknown"})
	r.server.Send(protocol.Key{Start: "start_unknown", Key: fake.Key, Lasts: 60_000})
	r.server.Send(protocol.Answer{Request: "request_unknown", Allow: true})
	r.server.Send(protocol.Choose{Request: "request_unknown", Choice: protocol.SwitchModel})

	// 3. Duplicate Start while Waiting updates key without spawning two agents.
	s1 := start(1)
	r.server.Send(s1)
	r.states("start_1", "waiting")
	s1Dup := start(1)
	s1Dup.Key = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	r.server.Send(s1Dup)
	r.server.Send(s1Dup)
	r.states("start_1", "waiting waiting waiting")
	if len(r.Look().Agents) != 1 {
		t.Fatalf("duplicate start spawned %d agents, want 1", len(r.Look().Agents))
	}

	// Approve and verify duplicate Start while Running does not spawn a second agent.
	if !r.Decide("start_1", true) {
		t.Fatal("expected Decide to succeed")
	}
	_ = r.runner.Agent(t, 1)
	fake.Eventually(t, "start_1 running", func() bool {
		return strings.HasSuffix(r.server.States("start_1"), "running")
	})
	r.server.Send(start(1))
	if len(r.Look().Agents) != 1 {
		t.Fatalf("duplicate start while running spawned %d agents, want 1", len(r.Look().Agents))
	}

	// 4. Pause & resume product via Products messages without disturbing running agent.
	r.server.Has(protocol.ForProduct{ID: fake.Product.ID, Name: fake.Product.Name, Others: protocol.Nobody, Work: protocol.Paused})
	fake.Eventually(t, "product marked paused", func() bool {
		held := r.Look().Held
		return len(held) == 1 && held[0].Work == protocol.Paused
	})
	r.server.Has(protocol.ForProduct{ID: fake.Product.ID, Name: fake.Product.Name, Others: protocol.Nobody, Work: protocol.Open})
	fake.Eventually(t, "product resumed", func() bool { return len(r.Look().Held) == 0 })

	// 5. Duplicate Key (nobody asked), duplicate Interrupt/Notify, duplicate Stop.
	r.server.Send(protocol.Key{Start: "start_1", Key: fake.Key, Lasts: 60_000})
	r.server.Send(protocol.Key{Start: "start_1", Key: fake.Key, Lasts: 60_000})
	r.server.Send(protocol.Interrupt{Start: "start_1"})
	r.server.Send(protocol.Interrupt{Start: "start_1"})
	r.server.Send(protocol.Notify{Start: "start_1"})
	r.server.Send(protocol.Notify{Start: "start_1"})

	r.server.Send(protocol.Stop{Start: "start_1"})
	r.server.Send(protocol.Stop{Start: "start_1"})
	fake.Eventually(t, "start_1 stopped", func() bool {
		return strings.HasSuffix(r.server.States("start_1"), "stopped")
	})

	// 6. Duplicate Start AFTER Stopped returns Stopped without starting a new agent.
	r.server.Send(start(1))
	time.Sleep(50 * time.Millisecond)
	if len(r.Look().Agents) != 0 {
		t.Fatalf("start after stopped revived agent: %+v", r.Look().Agents)
	}
}

// TestControlRestartStormConcurrentWithStops exercises concurrent settings
// restarts and StopAgent/Stop messages under -race.
func TestControlRestartStormConcurrentWithStops(t *testing.T) {
	r := set(t, nil)
	r.server.Connected(1)
	r.server.GiveKeys()
	for i := 1; i <= 3; i++ {
		s := start(i)
		r.server.Send(s)
		_ = r.runner.Agent(t, i)
		r.states(s.Start, "starting running")
	}

	// Change a permission so all 3 agents qualify for Restart.
	if err := r.Change("disallow deploy", func(s *settings.Settings) error {
		s.Permissions.Deploy = protocol.Never
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	r.server.Connected(2) // Reload renews the link after permission change.
	n, err := r.Restart("hardening test")
	if err != nil || n != 3 {
		t.Fatalf("Restart returned n=%d err=%v, want 3 nil", n, err)
	}
	// Stop two agents mid-restart while one completes restart, then stop it too.
	r.StopAgent("start_2")
	r.server.Send(protocol.Stop{Start: "start_3"})
	r.states("start_2", "starting running stopped")
	r.states("start_3", "starting running stopped")
	r.server.Send(protocol.Stop{Start: "start_1"})
	r.states("start_1", "starting running stopped")
}
