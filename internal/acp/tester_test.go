package acp

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/filter"
	"github.com/oknormal/cloudready-outpost/internal/keep"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

// Trial must return sandbox-refused hostnames even when the trial probe fails.
func TestTrialSurfacesRefusedWebsites(t *testing.T) {
	r := computer(t, true)
	r.job.Discovery = true
	wantErr := errors.New("probe failed")
	found, err := r.runner.Trial(t.Context(), r.job, func(string) {}, func(ctx context.Context, s *Session, _ string) error {
		s.refused(filter.Refusal{Name: "blocked.example", Why: filter.NotListed})
		return wantErr
	})
	if !errors.Is(err, wantErr) {
		t.Fatalf("expected %v, got %v", wantErr, err)
	}
	if !slices.Contains(found.Refused, "blocked.example") {
		t.Fatalf("expected refused hostname in found.Refused, got %v", found.Refused)
	}
}

// A login command can reach the gate before any ACP turn or MCP server exists.
func TestTrialCommandGateBeforeFirstTurn(t *testing.T) {
	r := computer(t, true)
	r.job.Discovery = true
	_, err := r.runner.Trial(t.Context(), r.job, func(string) {}, func(ctx context.Context, s *Session, _ string) error {
		out, err := os.CreateTemp(t.TempDir(), "quill")
		if err != nil {
			return err
		}
		defer out.Close()
		argv := []string{r.job.Kind.Command[0], "prints", "quill run pwd"}
		cmd, end, err := s.start(ctx, s.place.Work, argv, keep.Streams{Out: out})
		if err != nil {
			return err
		}
		defer end()
		if err := cmd.Wait(); err != nil {
			return err
		}
		if s.asking() {
			t.Error("command question left open")
		}
		said, err := os.ReadFile(out.Name())
		if err != nil {
			return err
		}
		if !strings.Contains(string(said), "Outpost: The person said no.") {
			t.Errorf("expected the trial to deny the command, got %q", said)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestTheTestSaysWhatItCanDo(t *testing.T) {
	both(t, func(t *testing.T, boxed bool) {
		// Of its own, because an Outpost that runs on this computer tests its agents in the usual one. It is short, for the sockets in it
		own, err := os.MkdirTemp("", "op-")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.RemoveAll(own) })
		t.Setenv("TMPDIR", own)
		t.Setenv("TMP", own)
		for flags, want := range map[string]protocol.Can{
			"":                 {Tools: protocol.Does, Asks: protocol.Does, Resume: protocol.Does, Steer: protocol.Doesnt, Limit: protocol.Untried},
			"--rash --forgets": {Tools: protocol.Does, Asks: protocol.Doesnt, Resume: protocol.Doesnt, Steer: protocol.Doesnt, Limit: protocol.Untried},
			"--shrugs":         {Tools: protocol.Does, Asks: protocol.Doesnt, Resume: protocol.Does, Steer: protocol.Doesnt, Limit: protocol.Untried},
			"--quits":          {Tools: protocol.Does, Asks: protocol.Does, Resume: protocol.Does, Steer: protocol.Doesnt, Limit: protocol.Untried},
			"--careful":        {Tools: protocol.Does, Asks: protocol.Does, Resume: protocol.Does, Steer: protocol.Doesnt, Limit: protocol.Untried},
			"--looks":          {Tools: protocol.Does, Asks: protocol.Does, Resume: protocol.Does, Steer: protocol.Doesnt, Limit: protocol.Untried},
			"--alone":          {Tools: protocol.Doesnt, Asks: protocol.Does, Resume: protocol.Does, Steer: protocol.Doesnt, Limit: protocol.Untried},
		} {
			r := computer(t, boxed)
			r.job.Kind.Command = append(r.job.Kind.Command, strings.Fields(flags)...)
			var checks []agents.TestCheck
			r.job.TestCheck = func(c agents.TestCheck) { checks = append(checks, c) }
			var doing []string
			found, err := r.runner.Test(t.Context(), r.job, func(s string) { doing = append(doing, s) })
			if err != nil || found.Can != want || found.Version != "1.0" {
				t.Errorf("%q: %+v %v", flags, found, err)
			}
			if len(doing) != 7 || doing[3] != "Checking file editing safeguards in Quill" {
				t.Error(doing)
			}
			latest := map[string]agents.TestCheck{}
			for _, c := range checks {
				latest[c.ID] = c
			}
			if len(latest) != 7 {
				t.Errorf("checks: %+v", checks)
			}
			for _, c := range latest {
				if c.State == "active" || c.State == "pending" {
					t.Errorf("unfinished check: %+v", c)
				}
			}
			wantDelivery := "queued"
			if flags == "--alone" {
				wantDelivery = "unknown"
			}
			if latest["start"].State != "passed" || latest["steer"].State != wantDelivery || latest["limit"].State != "unsupported" {
				t.Errorf("checks: %+v", latest)
			}
			if flags == "--alone" && (latest["tools"].State != "failed" || !strings.Contains(latest["tools"].Detail, "tool list")) {
				t.Errorf("tool failure: %+v", latest["tools"])
			}
			if flags == "--rash --forgets" && (latest["resume"].State != "failed") {
				t.Errorf("checks: %+v", latest)
			}
			if files, _ := os.ReadDir(r.folder); len(files) != 2 {
				t.Error("it left something:", files)
			}
			if left, _ := filepath.Glob(own + "/outpost-test-*"); len(left) > 0 {
				t.Error("this stays:", left)
			}
		}
	})
}

func TestAccessNeedsCompletedToolsAndRealFileChanges(t *testing.T) {
	both(t, func(t *testing.T, boxed bool) {
		for _, flags := range []string{"", "--access-refuses", "--access-claims", "--access-no-report", "--access-create-only", "--access-fails"} {
			t.Run(strings.TrimPrefix(flags, "--"), func(t *testing.T) {
				r := computer(t, boxed)
				r.job.Kind.Command = append(r.job.Kind.Command, strings.Fields(flags)...)
				checks := map[string]agents.TestCheck{}
				r.job.TestCheck = func(c agents.TestCheck) { checks[c.ID] = c }
				before := r.job.Settings
				found, err := r.runner.Test(t.Context(), r.job, func(string) {})
				if err != nil {
					t.Fatal(err)
				}
				if found.Can.Asks != protocol.Does {
					t.Fatalf("access changed permission enforcement: %+v", found.Can)
				}
				if !reflect.DeepEqual(r.job.Settings, before) {
					t.Fatal("changed the caller's settings")
				}
				command, edit := checks["command"], checks["edit"]
				if len(command.Commands) != 3 || command.Commands[0].Label != "pwd" || command.Commands[0].PolicyOnly || command.Commands[2].Label != "outpost status" {
					t.Fatal(command.Commands)
				}
				if command.Label != "Command access" || edit.Label != "File editing" {
					t.Fatal(checks)
				}
				wantCommand, wantEdit := "unknown", "unknown"
				if boxed && runtime.GOOS == "linux" && (flags == "" || flags == "--access-create-only") {
					wantCommand = "passed"
				}
				if flags == "" || flags == "--access-fails" {
					wantEdit = "passed"
				}
				if flags == "--access-fails" {
					wantCommand = "failed"
				}
				if command.State != wantCommand || edit.State != wantEdit {
					t.Fatalf("command=%+v edit=%+v", command, edit)
				}
				for _, name := range []string{"pwd", "git status", "outpost status"} {
					if !strings.Contains(command.Detail, name+": ") {
						t.Fatalf("missing outcome for %s: %s", name, command.Detail)
					}
				}
				if !boxed && command.Commands[2].State != "unknown" {
					t.Fatal(command.Commands)
				}
				if flags == "" {
					for _, name := range []string{"pwd", "git status"} {
						if !strings.Contains(command.Detail, name+": passed") {
							t.Fatal(command.Detail)
						}
					}
				}
			})
		}
	})
}

func TestAccessAllowsOnlyItsCurrentDisposableOperation(t *testing.T) {
	folder := t.TempDir()
	file := filepath.Join(folder, "access-edit.txt")
	host := &tester{folder: folder, allowCommand: "pwd", allowEdit: settings.Show(file)}
	for _, c := range []struct {
		of            protocol.Asked
		exact, folder string
		allow         bool
	}{
		{protocol.AskedCommands, "pwd", folder, true},
		{protocol.AskedCommands, "pwd; outpost status", folder, false},
		{protocol.AskedCommands, "outpost agents test gemini", folder, false},
		{protocol.AskedCommands, "pwd", filepath.Dir(folder), false},
		{protocol.AskedEdit, settings.Show(file), folder, true},
		{protocol.AskedEdit, filepath.Join(folder, "other.txt"), folder, false},
		{protocol.AskedEdit, settings.Show(file) + "\n/etc/passwd", folder, false},
		{protocol.AskedDeploy, "pwd", folder, false},
	} {
		answer, err := host.Ask(t.Context(), c.of, c.exact, c.folder)
		if err != nil || answer.Allow != c.allow {
			t.Errorf("%+v: %+v %v", c, answer, err)
		}
	}
}

func TestTheTestSaysWhyNot(t *testing.T) {
	both(t, func(t *testing.T, boxed bool) {
		r := computer(t, boxed)
		quill := r.job.Kind.Command[0]
		var unfit *agents.Unfit
		r.job.Kind.Command = []string{quill, "acp", "--terminal"}
		if _, err := r.runner.Test(t.Context(), r.job, func(string) {}); !errors.As(err, &unfit) || !unfit.Terminal || !strings.HasPrefix(unfit.Said, "Welcome\n") || !strings.HasSuffix(unfit.Said, "\nerror: stdin is not a terminal") {
			t.Error(err)
		}
		other, says := []string{"/bin/cat", "/nothing"}, "/nothing"
		if runtime.GOOS == "windows" {
			other, says = []string{filepath.Join(os.Getenv("SystemRoot"), "System32", "find.exe"), "/nothing"}, "find: "
		}
		r.job.Kind.Command = other
		if _, err := r.runner.Test(t.Context(), r.job, func(string) {}); !errors.As(err, &unfit) || unfit.Terminal || !strings.Contains(strings.ToLower(unfit.Said), says) {
			t.Error(err)
		}
		var failure *agents.Failure
		r.job.Kind.Command = []string{quill, "acp", "--limited"}
		if _, err := r.runner.Test(t.Context(), r.job, func(string) {}); !errors.As(err, &failure) || failure.Reason != protocol.Limit {
			t.Error(err)
		}
		os.Remove(r.home + "/.quill/login")
		r.job.Kind.Command = []string{quill, "acp"}
		if _, err := r.runner.Test(t.Context(), r.job, func(string) {}); !errors.As(err, &failure) || failure.Reason != protocol.NotLoggedIn {
			t.Error(err)
		}
	})
}

func TestWhatPastaSaysIsNotTheAgent(t *testing.T) {
	if said := shown("No routable interface for IPv6: IPv6 is disabled\nI have nothing to say\n"); said != "I have nothing to say" {
		t.Error(said)
	}
}

func TestQueuedMessageEchoIsNotDelivery(t *testing.T) {
	r := computer(t, false)
	r.job.Kind.Command = append(r.job.Kind.Command, "--ignore-queue")
	var state string
	r.job.TestCheck = func(c agents.TestCheck) {
		if c.ID == "steer" {
			state = c.State
		}
	}
	found, err := r.runner.Test(t.Context(), r.job, func(string) {})
	if err != nil || state != "unknown" || found.Can.Steer != protocol.Doesnt {
		t.Fatal(state, found.Can, err)
	}
}

func TestTrialRequiresExactCurrentReply(t *testing.T) {
	for _, mode := range []string{"--list-only", "--wrong-tool", "--print-only", "--extra-text", "--stale", "--alone", "--careful"} {
		t.Run(mode, func(t *testing.T) {
			r := computer(t, false)
			r.job.Kind.Command = append(r.job.Kind.Command, mode)
			var last agents.TestCheck
			r.job.TestCheck = func(c agents.TestCheck) {
				if c.ID == "tools" {
					last = c
				}
			}
			found, err := r.runner.Test(t.Context(), r.job, func(string) {})
			if err != nil {
				t.Fatal(err)
			}
			if (found.Can.Tools == protocol.Does) != (mode == "--careful") || (last.State == "passed") != (mode == "--careful") {
				t.Fatal(found.Can, last)
			}
			if mode == "--list-only" && last.State != "unknown" {
				t.Fatal(last)
			}
		})
	}
}
