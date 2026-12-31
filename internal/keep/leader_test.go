package keep

import (
	"context"
	"encoding/json/jsontext"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

type leaderHost struct {
	agents.Host
	started chan context.Context
	done    chan struct{}
}

func (h leaderHost) Helpers() []settings.Kind { return []settings.Kind{{ID: "codex", Name: "Codex"}} }
func (h leaderHost) HelpWith(ctx context.Context, r agents.HelpRequest) (string, error) {
	h.started <- ctx
	r.Verified("run_test")
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case <-h.done:
		return "work complete", nil
	}
}
func TestLeaderLifetime(t *testing.T) {
	for _, end := range []string{"pause", "interrupt", "shutdown", "complete"} {
		t.Run(end, func(t *testing.T) {
			folder := Resolved(t.TempDir())
			h := leaderHost{started: make(chan context.Context, 4), done: make(chan struct{})}
			a := &Agent{Keeper: &Keeper{Waiting: time.Second}, Job: agents.Job{Policy: &protocol.Policy{}, Role: protocol.ChatRole, Folder: folder}, Host: h, DelegateTools: func(func() string) func(context.Context, jsontext.Value) any { return nil }}
			defer a.noHelpers()
			input := jsontext.Value(fmt.Sprintf(`{"agent":"codex","folder":%q,"role":"planning","prompt":"work","lead":"workstream_one"}`, folder))
			result, err := a.ask(t.Context(), input)
			if err != nil || !strings.Contains(result, "run_test") {
				t.Fatal(result, err)
			}
			leader := <-h.started
			var key string
			a.mu.Lock()
			for k := range a.helps {
				key = k
			}
			a.mu.Unlock()
			if _, err = a.ask(t.Context(), input); err == nil {
				t.Fatal("duplicate leader")
			}
			if _, err = a.ask(t.Context(), jsontext.Value(strings.Replace(string(input), `,"lead":"workstream_one"`, "", 1))); err != nil {
				t.Fatal(err)
			}
			ordinary := <-h.started
			a.FinishTurn()
			poll, cancel := context.WithCancel(t.Context())
			cancel()
			if _, err := a.ask(poll, jsontext.Value(fmt.Sprintf(`{"wait":%q}`, key))); err != context.Canceled {
				t.Fatal(err)
			}
			a.FinishTurn()
			if ordinary.Err() == nil || leader.Err() != nil {
				t.Fatal("wrong lifetime")
			}
			switch end {
			case "pause":
				if _, err = a.ask(t.Context(), jsontext.Value(`{"stop_leader":"workstream_one"}`)); err != nil {
					t.Fatal(err)
				}
			case "interrupt":
				a.StopHelpers()
			case "shutdown":
				a.noHelpers()
			case "complete":
				close(h.done)
				result, err = a.ask(t.Context(), jsontext.Value(fmt.Sprintf(`{"wait":%q}`, key)))
				if err != nil || !strings.Contains(result, "work complete") {
					t.Fatal(result, err)
				}
			}
			select {
			case <-leader.Done():
			case <-time.After(time.Second):
				t.Fatal("leader leaked")
			}
		})
	}
}
func TestRejectInvalidLeader(t *testing.T) {
	a := &Agent{Host: leaderHost{}, Job: agents.Job{Policy: &protocol.Policy{}}, DelegateTools: func(func() string) func(context.Context, jsontext.Value) any { return nil }}
	for _, input := range []string{`{"lead":"workstream_one","role":"execution","agent":"codex","prompt":"run","folder":"/"}`, `{"stop_leader":"workstream_one","wait":"x"}`, `{"lead":"invalid","role":"planning"}`} {
		if _, err := a.wantedHelp(jsontext.Value(input)); err == nil {
			t.Fatal(input)
		}
	}
	a.Job.Helps = "parent"
	if _, err := a.wantedHelp(jsontext.Value(`{"stop_leader":"workstream_one"}`)); err == nil {
		t.Fatal("nested supervision")
	}
}
