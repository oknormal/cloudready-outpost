package acp

import (
	"context"
	"errors"
	"io"
	"os"
	"runtime"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/keep"
	"github.com/oknormal/cloudready-outpost/internal/known"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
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
	// The operator can run Google's terminal flow inside the same box.
	// Connect the CLI directly to the terminal, never the Go test log.
	if action := os.Getenv("OUTPOST_AGY_AUTH"); action != "" {
		if action != "status" && action != "login" {
			t.Fatal("expected status or login")
		}
		job.Discovery = true // no MCP servers or product connection
		found, err := r.Trial(t.Context(), job, func(string) {}, func(ctx context.Context, session *Session, _ string) error {
			argv := []string{kind.Command[0], "login", "--status"}
			streams := keep.Streams{Err: io.Discard}
			if action == "login" {
				tty, e := os.OpenFile("/dev/tty", os.O_RDWR, 0)
				if e != nil {
					return errors.New("run this yourself in an interactive terminal")
				}
				defer tty.Close()
				streams = keep.Streams{In: tty, Out: tty, Err: tty}
				argv = []string{kind.Command[0], "acp", "--login"}
			}
			cmd, closeBox, e := session.start(ctx, session.place.Work, argv, streams)
			if e != nil {
				return errors.New("could not start isolated agy")
			}
			defer closeBox()
			if cmd.Wait() != nil {
				return errors.New("isolated agy did not confirm sign-in")
			}
			return nil
		})
		if len(found.Refused) > 0 {
			t.Log("sandbox proxy refused hostnames:", found.Refused)
		}
		if err != nil {
			t.Fatal(err)
		}
		t.Log("isolated agy auth command completed")
		return
	}
	job.TestCheck = func(c agents.TestCheck) {
		if len(c.Commands) > 0 {
			t.Log(c.ID, c.State, c.Commands)
		} else {
			t.Log(c.ID, c.State)
		}
	}
	found, err := r.Test(t.Context(), job, func(string) {})
	t.Log(found.Can)
	if len(found.Refused) > 0 {
		t.Log("sandbox proxy refused hostnames:", found.Refused)
	}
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
