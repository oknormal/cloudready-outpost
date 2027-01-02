package keep

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
)

// An agent can put a link where its folder was. The next one would get what that leads to.
func TestAFolderThatLeadsElsewhere(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the folder that was chosen can have links there")
	}
	a, _, _ := one(t)
	shop := a.Job.Folder
	home := filepath.Dir(filepath.Dir(shop))
	if job, _, err := a.Keeper.Around(t.Context(), a.Job); err != nil || job.Folder != shop || job.Project != shop {
		t.Fatal("as it was chosen:", job.Folder, job.Project, err)
	}
	gone := func(what string) {
		t.Helper()
		job, _, err := a.Keeper.Around(t.Context(), a.Job)
		var why *agents.Failure
		if !errors.As(err, &why) || why.Reason != protocol.FolderGone {
			t.Errorf("%s: it works in %s, %v", what, job.Folder, err)
		}
	}
	private := filepath.Join(home, "private")
	works(t, os.Mkdir(private, 0o700))
	works(t, os.Rename(shop, shop+"-before"))
	works(t, os.Symlink(private, shop))
	gone("a link in its place")
	works(t, os.Remove(shop))
	works(t, os.Symlink(shop+"-before", shop))
	gone("a link to where it is now")
	// The same with a folder above it
	works(t, os.Remove(shop))
	works(t, os.Mkdir(filepath.Join(private, "shop"), 0o700))
	works(t, os.Rename(filepath.Dir(shop), filepath.Join(home, "before")))
	works(t, os.Symlink(private, filepath.Dir(shop)))
	gone("a link above it")
}

func TestTheProjectThatAnAgentStartsIn(t *testing.T) {
	a, _, _ := one(t)
	shop := a.Job.Folder
	outside := filepath.Join(filepath.Dir(shop), "other")
	works(t, os.Mkdir(outside, 0o700))
	works(t, os.WriteFile(filepath.Join(shop, "file"), nil, 0o600))
	starts := func(project string, change func(*agents.Job)) string {
		t.Helper()
		job := a.Job
		job.Project = project
		if change != nil {
			change(&job)
		}
		job, _, err := a.Keeper.Around(t.Context(), job)
		if err != nil {
			t.Fatal(project, err)
		}
		return job.Project
	}
	everywhere := func(j *agents.Job) { j.Sandbox = protocol.SandboxOff }
	helper := func(j *agents.Job) { everywhere(j); j.Helps = "Claude Code" }
	ofSomeone := func(j *agents.Job) { helper(j); j.By = "user_2" }
	for _, c := range []struct {
		name, project, want string
		change              func(*agents.Job)
	}{
		{"one in the folder", filepath.Join(shop, "src"), filepath.Join(shop, "src"), nil},
		{"none", "", shop, nil},
		{"one that is gone", filepath.Join(shop, "gone"), shop, nil},
		{"a file", filepath.Join(shop, "file"), shop, nil},
		{"one outside", outside, shop, nil},
		{"one outside, without the sandbox", outside, shop, everywhere},
		{"that of the agent that it helps", outside, outside, helper},
		{"the same for an agent of someone else", outside, shop, ofSomeone},
	} {
		if got := starts(c.project, c.change); got != c.want {
			t.Errorf("%s: %s", c.name, got)
		}
	}
	if runtime.GOOS == "windows" {
		return
	}
	works(t, os.Symlink(outside, filepath.Join(shop, "link")))
	works(t, os.Symlink(filepath.Join(shop, "src"), filepath.Join(shop, "within")))
	if got := starts(filepath.Join(shop, "link"), nil); got != shop {
		t.Error("through a link that leads out:", got)
	}
	if got := starts(filepath.Join(shop, "within"), nil); got != filepath.Join(shop, "src") {
		t.Error("through a link that stays in it:", got)
	}
}

func works(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
