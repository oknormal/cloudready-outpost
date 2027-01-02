package remote

import (
	"os"
	"os/exec"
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

// Git takes all of these, and GitHub too.
var ordinary = []string{"fix/größe", "修正", "fix(login)", "sam's-fix", "feat!", "a,b", "a&b", "100%", "#12-fix", `"quoted"`, "$(touch${IFS}RAN)", "a;b", "x`id`"}

func TestBranchesWithOtherNames(t *testing.T) {
	r := set(t, func(r *try) {
		for _, b := range ordinary {
			hub.Git(t, r.folder, "branch", b)
		}
	})
	for _, b := range ordinary {
		done, err := r.push(b, false)
		if err != nil {
			t.Errorf("%s: %v", b, err)
			continue
		}
		r.then(done) // the agent runs it without a question, so the name has to be quoted
		if hub.Git(t, r.folder, "rev-parse", "origin/"+b) != hub.Git(t, r.folder, "rev-parse", b) {
			t.Errorf("git in the folder doesn't know about the push of %s", b)
		}
		if _, err := exec.LookPath("pwsh"); err == nil {
			cmd := exec.Command("pwsh", "-NoProfile", "-NonInteractive", "-Command", strings.Replace(done.PowerShell, "origin/", "more/", 1))
			cmd.Dir = r.folder
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Errorf("%s: %s", done.PowerShell, out)
			}
		}
	}
	if said := hub.Git(t, r.folder, "status", "--porcelain"); said != "" {
		t.Error("a name ran something:", said)
	}
	for _, b := range []string{"", "-f", "--all", "+main", "main:main", ":main", "refs/heads/main", "HEAD", "@", "a b", "a..b", "a\nb", "*", "a~1", "a^", "x.lock", "x.lock/a", "@{u}", "a\\b",
		"a/.b", "/a", "a/", "a.", "a\u202eb", "a\u200bb", "a\xffb"} {
		if a, err := r.Push(t.Context(), "", "origin", b, false); err == nil {
			t.Errorf("%q is no branch: %s", b, a.Exact)
		}
	}
}

func TestFetchBranchesWithOtherNames(t *testing.T) {
	r := set(t, nil)
	shop := r.hub.Folder + "/shop.git"
	for _, b := range ordinary {
		hub.Git(t, shop, "branch", b, "main")
	}
	hub.Git(t, shop, "branch", "a\u200bb", "main")
	done := r.fetched()
	has := hub.Git(t, r.folder, "-c", "core.quotePath=false", "branch", "-r")
	for _, b := range ordinary {
		if !strings.Contains(has, "origin/"+b) {
			t.Errorf("%s isn't there", b)
		}
	}
	if !strings.Contains(done.Text, `because of their names: "a\u200bb".`) {
		t.Error(done.Text)
	}
	if _, err := os.Stat(r.folder + "/RAN"); err == nil {
		t.Error("a name ran something")
	}
}

// The agent runs the command after a fetch without a question, and can write to its files before.
func TestChangedFilesOfAFetch(t *testing.T) {
	r := set(t, func(r *try) { hub.Git(t, r.hub.Folder+"/shop.git", "branch", "theirs", "main") })
	hub.Git(t, r.folder, "tag", "v1", "main")
	done, err := r.Fetch(t.Context(), "", "origin")
	if err != nil {
		t.Fatal(err)
	}
	before := hub.Git(t, r.folder, "for-each-ref", "refs/heads", "refs/tags", "refs/remotes/other")
	commit := hub.Git(t, r.folder, "rev-parse", "feature")
	f, err := os.OpenFile(done.Files["refs"], os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{"update refs/heads/main", "create refs/heads/made", "update refs/tags/v1", "update refs/remotes/other/x", "create refs/remotes/origin/y", "update \"refs/heads/main\"", "update HEAD"} {
		f.WriteString(line + " " + commit + "\n")
	}
	f.WriteString("delete refs/heads/main\nverify refs/heads/main\n")
	f.Close()
	r.then(done)
	if after := hub.Git(t, r.folder, "for-each-ref", "refs/heads", "refs/tags", "refs/remotes/other"); after != before {
		t.Error(after)
	}
	if has := hub.Git(t, r.folder, "branch", "-r"); !strings.Contains(has, "origin/theirs") || strings.Contains(has, "origin/y") {
		t.Error(has)
	}
}
