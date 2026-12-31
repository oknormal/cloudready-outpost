package keep

import (
	"context"
	"encoding/json/jsontext"
	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"strings"
	"testing"
	"time"
)

func TestManagedHelperRefusesUntrustedOverrides(t *testing.T) {
	a := &Agent{Job: agents.Job{Policy: &protocol.Policy{}}}
	for _, raw := range []string{`{"agent":"codex","prompt":"work","model":"chosen"}`, `{"agent":"codex","prompt":"work","effort":"high"}`} {
		if _, err := a.wantedHelp(jsontext.Value(raw)); err == nil {
			t.Fatal("accepted agent supplied override")
		}
	}
	tool := askTool(nil, true)
	if strings.Contains(tool.Description, "names that agent") || tool.Input.Properties["model"].Type != "" {
		t.Fatal("managed tool retained legacy restrictions or override fields")
	}
}
func TestWaitingExposesVerifiedWorkerImmediately(t *testing.T) {
	h := &helping{name: "worker", over: make(chan struct{}), verified: make(chan struct{})}
	a := &Agent{Keeper: &Keeper{Waiting: time.Second}, helps: map[string]*helping{"pending": h}}
	go func() {
		time.Sleep(time.Millisecond)
		a.mu.Lock()
		h.run = "run_verified"
		close(h.verified)
		a.mu.Unlock()
	}()
	result, err := a.ask(context.Background(), jsontext.Value(`{"wait":"pending"}`))
	if err != nil || !strings.Contains(result, "run_verified") {
		t.Fatal(result, err)
	}
	close(h.over)
	h.text = "Done"
	result, err = a.ask(t.Context(), jsontext.Value(`{"wait":"pending"}`))
	if err != nil || !strings.Contains(result, "run_verified") {
		t.Fatal(result, err)
	}
}
