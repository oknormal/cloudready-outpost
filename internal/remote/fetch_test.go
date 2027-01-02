package remote

import (
	"strings"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/fake/hub"
)

// fetched is a fetch, with what the agent is told to do after it.
func (r *try) fetched() Done {
	r.Helper()
	done, err := r.Fetch(r.Context(), "", "origin")
	if err != nil {
		r.Fatal(err)
	}
	if done.Then != "" {
		r.then(done) // fails when the command does
	}
	return done
}

// A release: a tag with a message on a commit that the folder has already, and a branch besides.
func TestATagOnACommitThatIsThere(t *testing.T) {
	r := set(t, nil)
	shop := r.hub.Folder + "/shop.git"
	hub.Git(t, shop, "tag", "-a", "v1", "-m", "first release", "main")
	hub.Git(t, shop, "branch", "release", "main")
	r.fetched()
	if hub.Git(t, r.folder, "rev-parse", "v1", "origin/release") != hub.Git(t, shop, "rev-parse", "v1", "release") {
		t.Error("the tag or the branch isn't there")
	}
}

func TestABranchThatIsGone(t *testing.T) {
	r := set(t, func(r *try) {
		for _, b := range []string{"fix", "feat/one", "old"} {
			hub.Git(t, r.hub.Folder+"/shop.git", "branch", b, "main")
		}
	})
	shop := r.hub.Folder + "/shop.git"
	r.fetched()
	hub.Git(t, r.folder, "remote", "set-head", "origin", "main")
	other := t.TempDir()
	hub.Git(t, other, "clone", "-q", shop, ".")
	hub.Git(t, other, "push", "-q", "origin", ":fix", ":feat/one", ":old")
	hub.Git(t, other, "commit", "-q", "--allow-empty", "-m", "of someone else")
	hub.Git(t, other, "push", "-q", "origin", "main", "main:fix/login", "main:feat")
	done := r.fetched()
	// Two are in the way of new ones. The third stays, as with git fetch, and the agent hears of it
	if !strings.Contains(done.Text, "still in your folder: old.") || strings.Contains(done.Text, "HEAD") {
		t.Error(done.Text)
	}
	if got := hub.Git(t, r.folder, "for-each-ref", "--format=%(refname:lstrip=3) %(contents:subject)", "refs/remotes"); got !=
		"HEAD of someone else\nfeat of someone else\nfix/login of someone else\nmain of someone else\nold first" {
		t.Error(got)
	}
	if done := r.fetched(); done.Then != "" || !strings.Contains(done.Text, "Nothing is new") || !strings.Contains(done.Text, "folder: old.") {
		t.Error(done)
	}
	hub.Git(t, r.folder, "config", "--global", "fetch.prune", "true")
	if done := r.fetched(); strings.Contains(done.Text, "still in your folder") || strings.Contains(hub.Git(t, r.folder, "branch", "-r"), "old") {
		t.Error(done)
	}
}
