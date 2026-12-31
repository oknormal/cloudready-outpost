package remote

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/fake/hub"
)

func (r *try) deploy(operation, oid string) (DeployResult, error) {
	r.Helper()
	action, err := r.Deploy(r.Context(), r.folder, operation, oid)
	if err != nil {
		return DeployResult{}, err
	}
	return action.Do(r.Context())
}

func (r *try) holder(message string) string {
	r.Helper()
	tree := hub.Git(r.T, r.folder, "hash-object", "-t", "tree", "-w", os.DevNull)
	return hub.Git(r.T, r.folder, "commit-tree", tree, "-m", message)
}

func TestDeployTurn(t *testing.T) {
	r := set(t, nil)
	first := r.holder(`{"host":"first","startedAt":"2026-12-18T01:00:00Z","commit":"deployed"}`)
	next := r.holder(`{"host":"next"}`)
	if read, err := r.deploy("read-turn", ""); read.Holder != nil || err != nil {
		t.Fatal(read, err)
	}
	if _, err := r.deploy("acquire", first); err != nil {
		t.Fatal(err)
	}
	for _, competing := range []string{first, next} {
		if _, err := r.deploy("acquire", competing); !errors.Is(err, ErrDeployConflict) {
			t.Fatalf("acquired an occupied turn with %s: %v", competing, err)
		}
	}
	got, err := r.deploy("read-turn", "")
	if err != nil || got.Holder == nil || *got.Holder != (DeployHolder{first, "first", "2026-12-18T01:00:00Z", "deployed"}) {
		t.Fatalf("holder = %+v, %v", got.Holder, err)
	}
	if _, err := r.deploy("release", first); err != nil {
		t.Fatal(err)
	}
	if _, err := r.deploy("acquire", next); err != nil {
		t.Fatal(err)
	}
	if _, err := r.deploy("release", first); !errors.Is(err, ErrDeployConflict) {
		t.Fatal("released a newer holder using an expired lease:", err)
	}
	got, err = r.deploy("read-turn", "")
	if err != nil || got.Holder == nil || got.Holder.SHA != next || got.Holder.StartedAt == "" {
		t.Fatalf("holder = %+v, %v", got.Holder, err)
	}
	if _, err := r.deploy("release", next); err != nil {
		t.Fatal(err)
	}
	if _, err := r.deploy("release", next); err != nil {
		t.Fatal("releasing an already absent turn:", err)
	}
	regular := hub.Git(t, r.folder, "rev-parse", "main")
	if _, err := r.deploy("acquire", regular); err == nil {
		t.Fatal("a regular commit was accepted as a holder")
	}
}

func TestDeployMarkerOnlyMovesForwardOnMain(t *testing.T) {
	r := set(t, nil)
	first := hub.Git(t, r.folder, "rev-parse", "main^")
	next := hub.Git(t, r.folder, "rev-parse", "main")
	unlanded := hub.Git(t, r.folder, "rev-parse", "feature")
	if read, err := r.deploy("read-prod", ""); read.Commit != "" || err != nil {
		t.Fatal(read, err)
	}
	if _, err := r.deploy("record", unlanded); err == nil {
		t.Fatal("recorded a commit outside origin/main")
	}
	if _, err := r.deploy("record", first); err != nil {
		t.Fatal(err)
	}
	if _, err := r.push("main", false); err != nil {
		t.Fatal(err)
	}
	if _, err := r.deploy("record", next); err != nil {
		t.Fatal(err)
	}
	if _, err := r.deploy("record", first); err == nil {
		t.Fatal("the prod marker was rewound")
	}
	if read, err := r.deploy("read-prod", ""); read.Commit != next || err != nil {
		t.Fatal(read, err)
	}
}

func TestDeployRefRejectsUnexpectedArgumentsAndOriginChanges(t *testing.T) {
	r := set(t, nil)
	oid := r.holder(`{"host":"first"}`)
	for _, args := range [][2]string{
		{"push", oid}, {"refs/heads/main", oid}, {"release", "HEAD"}, {"record", "+" + oid},
		{"acquire", oid + ":refs/heads/main"}, {"read-prod", oid}, {"read-turn", oid},
	} {
		if _, err := r.Deploy(t.Context(), r.folder, args[0], args[1]); err == nil {
			t.Errorf("accepted %q", args)
		}
	}
	if _, err := r.Deploy(t.Context(), t.TempDir(), "acquire", oid); err == nil {
		t.Error("accepted a folder outside of the agent's repositories")
	}

	r.Everywhere(filepath.Join(r.folder, "closed"))
	action, err := r.Deploy(t.Context(), r.folder, "acquire", oid)
	if err != nil {
		t.Fatal(err)
	}
	hub.Git(t, r.folder, "remote", "set-url", "origin", r.hub.Address+"/changed")
	if _, err := action.Do(t.Context()); err == nil {
		t.Fatal("a changed origin was used")
	}
}

func TestDeployTurnConcurrentAcquisition(t *testing.T) {
	r := set(t, nil)
	oid := r.holder(`{"host":"same"}`)
	other, err := Look(t.Context(), t.TempDir(), r.found)
	if err != nil {
		t.Fatal(err)
	}
	started := make(chan struct{})
	results := make(chan error, 2)
	for _, remotes := range []*Remotes{r.Remotes, other} {
		action, err := remotes.Deploy(t.Context(), r.folder, "acquire", oid)
		if err != nil {
			t.Fatal(err)
		}
		go func() {
			<-started
			_, err := action.Do(t.Context())
			results <- err
		}()
	}
	close(started)
	first, second := <-results, <-results
	if first == nil {
		first, second = second, first
	}
	if second != nil || !errors.Is(first, ErrDeployConflict) {
		t.Fatalf("one acquisition should succeed and the other should conflict: %v, %v", first, second)
	}
}

func TestDeployRefRequiresTheGitLogin(t *testing.T) {
	r := set(t, nil)
	oid := r.holder(`{"host":"first"}`)
	if err := os.Remove(filepath.Join(os.Getenv("HOME"), ".git-credentials")); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][2]string{{"acquire", oid}, {"release", oid}, {"record", oid}, {"read-turn", ""}, {"read-prod", ""}} {
		if _, err := r.deploy(args[0], args[1]); err == nil || errors.Is(err, ErrDeployConflict) {
			t.Errorf("%s treated missing authentication as a usable ref: %v", args[0], err)
		}
	}
}
