package link_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/fake"
	"github.com/oknormal/cloudready-outpost/internal/link"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
)

// TestLinkReconnectStormAndOutboxConcurrency hammers rapid server drops,
// Renew calls, and concurrent Outbox Put/Restart cycles under -race.
func TestLinkReconnectStormAndOutboxConcurrency(t *testing.T) {
	times := fake.Quick
	times.Pauses = []time.Duration{5 * time.Millisecond, 10 * time.Millisecond}
	r := begin(t, times, nil)
	r.server.Connected(1)

	var wg sync.WaitGroup
	// Concurrent outbox producer while connections drop rapidly.
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := range 40 {
			r.out.Put(protocol.Agent{Start: fmt.Sprintf("start_storm_%d", i), State: protocol.Running, Agent: protocol.ClaudeCode})
			if i%7 == 0 {
				r.link.Renew()
			}
			time.Sleep(2 * time.Millisecond)
		}
	}()

	// Rapid server drop / reconnect storm.
	for n := 2; n <= 12; n++ {
		r.server.Drop()
		r.server.Connected(n)
	}
	wg.Wait()

	// After the storm settles, messages flow cleanly in order.
	r.server.Send(protocol.Name{Start: "start_1", Name: "after-storm"})
	fake.Eventually(t, "message arrives after reconnect storm", func() bool {
		for _, m := range r.got() {
			if n, ok := m.(protocol.Name); ok && n.Name == "after-storm" {
				return true
			}
		}
		return false
	})
	r.out.Put(protocol.Agent{Start: "start_final", State: protocol.Running, Agent: protocol.ClaudeCode})
	r.out.Put(protocol.Agent{Start: "start_final", State: protocol.Stopped, Agent: protocol.ClaudeCode})
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	r.out.Empty(ctx)
	fake.Eventually(t, "final states arrive in order", func() bool {
		return r.server.States("start_final") == "running stopped"
	})
}

// TestLinkEmptySpeaksConflictAndEmptyPausesNoPanic ensures malformed 409 bodies
// (empty speaks list) and zero-length Pauses never panic.
func TestLinkEmptySpeaksConflictAndEmptyPausesNoPanic(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusConflict)
		w.Write([]byte(`{"speaks":[]}`))
	}))
	defer srv.Close()

	times := fake.Quick
	times.Pauses = nil
	times.Wait = 5 * time.Millisecond
	s := &side{out: link.NewOutbox()}
	l := link.New(link.NewClient(srv.URL, credential, "0.1.0"), s, s.out, times)
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	err := l.Run(ctx)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected deadline exceeded (no panic), got %v", err)
	}
}

// TestLinkWatchExitsCleanlyWithoutParentCancel verifies that returning on
// ErrLoggedOut or ErrTooOld stops the background watch goroutine instead of leaking it.
func TestLinkWatchExitsCleanlyWithoutParentCancel(t *testing.T) {
	base := runtime.NumGoroutine()
	parentCtx, parentCancel := context.WithCancel(context.Background())
	defer parentCancel()

	server := fake.NewServer(t)
	server.Know("") // triggers ErrLoggedOut immediately
	for range 15 {
		s := &side{out: link.NewOutbox()}
		l := link.New(link.NewClient(server.URL, credential, "0.1.0"), s, s.out, fake.Quick)
		if err := l.Run(parentCtx); !errors.Is(err, link.ErrLoggedOut) {
			t.Fatalf("expected ErrLoggedOut, got %v", err)
		}
	}
	fake.Eventually(t, "watch goroutines exit on ErrLoggedOut", func() bool {
		return runtime.NumGoroutine() <= base+6
	})
}

// TestOutboxConcurrentRestartAndPutSafe stresses Outbox.Put, Outbox.Restart,
// and Outbox.Empty concurrently under -race.
func TestOutboxConcurrentRestartAndPutSafe(t *testing.T) {
	out := link.NewOutbox()
	var wg sync.WaitGroup
	for i := range 8 {
		i := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range 50 {
				if j%5 == 0 {
					out.Restart(protocol.Agent{Start: fmt.Sprintf("r_%d_%d", i, j), State: protocol.Running, Agent: protocol.ClaudeCode})
				} else {
					out.Put(protocol.Agent{Start: fmt.Sprintf("p_%d_%d", i, j), State: protocol.Running, Agent: protocol.ClaudeCode})
				}
			}
		}()
	}
	wg.Wait()
	out.Restart()
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	out.Empty(ctx)
}
