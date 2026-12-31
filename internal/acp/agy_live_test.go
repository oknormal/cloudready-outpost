package acp

import (
	"errors"
	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/keep"
	"github.com/oknormal/cloudready-outpost/internal/known"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
	"os"
	"runtime"
	"testing"
)

// Opt in only on an authorized Linux installation. Never log provider text.
// This uses the real sandbox and temporary store. It sends live test prompts.
func TestLocalAntigravity(t *testing.T) {
	if runtime.GOOS != "linux" || os.Getenv("OUTPOST_TRY_AGY") != "1" {
		t.Skip("opt-in live test only")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = os.Lstat(home + "/.gemini/antigravity-cli"); err != nil {
		t.Fatal("Sign in with agy before testing.")
	}
	root, e := os.MkdirTemp(home, ".op-trial-")
	if e != nil {
		t.Fatal(e)
	}
	defer os.RemoveAll(root)
	store := settings.Store{Folder: root}
	t.Setenv("OUTPOST_HOME", store.Folder)
	var kind settings.Kind
	for _, k := range known.Find(nil) {
		if k.ID == "antigravity" {
			kind = k
		}
	}
	if kind.ID == "" {
		t.Fatal("not detected")
	}
	t.Log("detected", kind.ID, kind.Way)
	if kind.On || kind.First {
		t.Fatal("discovery must not activate the agent")
	}
	r := Runner{Keeper: &keep.Keeper{Store: store, Self: self}, Version: "dev"}
	job := agents.Job{Start: "start_test", Settings: settings.Defaults(), Kind: kind, Sandbox: protocol.SandboxOn}
	job.TestCheck = func(c agents.TestCheck) { t.Log(c.ID, c.State) }
	found, err := r.Test(t.Context(), job, func(string) {})
	t.Log(found.Can)
	if err != nil {
		var f *agents.Failure
		var wrong *Wrong
		if errors.As(err, &wrong) {
			t.Log("ACP error code", wrong.Code)
		}
		if errors.As(err, &f) {
			t.Log("trial failure", f.Reason)
		}
		t.Fatalf("trial error %T", err)
	}
	if found.Can.Tools != protocol.Does {
		t.Fatal("unverified reply")
	}
}
