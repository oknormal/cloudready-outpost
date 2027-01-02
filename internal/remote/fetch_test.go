package remote

import (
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
