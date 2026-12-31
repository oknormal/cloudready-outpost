package acp

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
)

func TestTheTestSaysWhatItCanDo(t *testing.T) {
	both(t, func(t *testing.T, boxed bool) {
		for flags, want := range map[string]protocol.Can{
			"":                 {Tools: protocol.Does, Asks: protocol.Does, Resume: protocol.Does, Steer: protocol.Doesnt, Limit: protocol.Untried},
			"--rash --forgets": {Tools: protocol.Does, Asks: protocol.Doesnt, Resume: protocol.Doesnt, Steer: protocol.Doesnt, Limit: protocol.Untried},
			"--shrugs":         {Tools: protocol.Does, Asks: protocol.Doesnt, Resume: protocol.Does, Steer: protocol.Doesnt, Limit: protocol.Untried},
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
			if len(doing) != 5 || doing[3] != "Testing file edit approval in Quill" {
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
			if latest["start"].State != "passed" || latest["steer"].State != "unsupported" || latest["limit"].State != "unsupported" {
				t.Errorf("checks: %+v", latest)
			}
			if flags == "--alone" && (latest["tools"].State != "failed" || !strings.Contains(latest["tools"].Detail, "tool list")) {
				t.Errorf("tool failure: %+v", latest["tools"])
			}
			if flags == "--rash --forgets" && (latest["command"].State != "failed" || latest["resume"].State != "failed") {
				t.Errorf("checks: %+v", latest)
			}
			if files, _ := os.ReadDir(r.folder); len(files) != 2 {
				t.Error("it left something:", files)
			}
			if left, _ := filepath.Glob(os.TempDir() + "/outpost-test-*"); len(left) > 0 {
				t.Error("this stays:", left)
			}
		}
	})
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
		os.Remove(r.home + "/.quill/login")
		r.job.Kind.Command = []string{quill, "acp"}
		var failure *agents.Failure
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
