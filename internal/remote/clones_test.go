package remote

import (
	"bytes"
	"compress/zlib"
	"crypto/rand"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/fake/hub"
)

// Push and fetch work in all usual kinds of clones, and don't write the history once more.
func TestKindsOfClones(t *testing.T) {
	for name, how := range map[string][]string{"full": nil, "without files": {"--filter=blob:none"}, "without folders": {"--filter=tree:0"}, "shallow": {"--depth=2"}} {
		t.Run(name, func(t *testing.T) {
			var others string
			lines := make([]string, 2000)
			for i := range lines {
				lines[i] = rand.Text()
			}
			// A long file with one line that is different, so that git sends only the difference
			change := func(version string) {
				os.WriteFile(others+"/long", []byte(version+"\n"+strings.Join(lines, "\n")), 0o600)
				hub.Git(t, others, "add", ".")
				hub.Git(t, others, "commit", "-qm", version)
			}
			r := set(t, func(r *try) {
				hub.Git(t, os.Getenv("HOME"), "config", "--global", "http.postBuffer", "50000000")
				others = r.folder
				shop := r.hub.Folder + "/shop.git"
				hub.Git(t, shop, "config", "uploadpack.allowFilter", "true")
				hub.Git(t, shop, "config", "uploadpack.allowAnySHA1InWant", "true")
				hub.Git(t, others, "switch", "-q", "main")
				for _, version := range []string{"one", "two", "three"} {
					large := make([]byte, 2<<20)
					rand.Read(large)
					os.WriteFile(others+"/large", large, 0o600)
					change(version)
				}
				hub.Git(t, others, "push", "-q", shop, "main")
				others = os.Getenv("HOME") + "/source"
				if err := os.Rename(r.folder, others); err != nil {
					t.Fatal(err)
				}
				r.folder = os.Getenv("HOME") + "/dev/other"
				hub.Git(t, os.Getenv("HOME"), append(append([]string{"clone", "-q"}, how...), r.hub.Address, r.folder)...)
				hub.Git(t, r.folder, "switch", "-qc", "mine")
				os.WriteFile(r.folder+"/new", []byte("new"), 0o600)
				hub.Git(t, r.folder, "add", ".")
				hub.Git(t, r.folder, "commit", "-qm", "mine")
				change("four")
				change("five")
				hub.Git(t, others, "push", "-q", shop, "main")
				hub.Git(t, r.folder, "fetch", "-q") // in a partial clone these have no files now
			})
			change("six")
			hub.Git(t, others, "checkout", "-q", "HEAD~4", "--", "long") // one that such a clone never had
			hub.Git(t, others, "commit", "-qm", "two again")
			hub.Git(t, others, "push", "-q", r.hub.Folder+"/shop.git", "main")
			t.Setenv("GIT_NO_LAZY_FETCH", "1") // an agent can't get them by itself

			if _, err := r.push("mine", false); err != nil {
				t.Errorf("push: %v", err)
			} else if got := hub.Git(t, r.hub.Folder+"/shop.git", "show", "mine:new"); got != "new" {
				t.Error("the file isn't there:", got)
			}
			done, err := r.Fetch(t.Context(), "", "origin")
			if err != nil {
				t.Fatalf("fetch: %v", err)
			}
			r.then(done)
			for commit, version := range map[string]string{"origin/main": "two", "origin/main~1": "six"} {
				if got, _, _ := strings.Cut(hub.Git(t, r.folder, "show", commit+":long"), "\n"); got != version {
					t.Errorf("%s has %q, not %q", commit, got, version)
				}
			}
			size := int64(0)
			filepath.WalkDir(r.path(r.repositories[0]), func(_ string, e fs.DirEntry, err error) error {
				if info, err := e.Info(); err == nil && !e.IsDir() {
					size += info.Size()
				}
				return err
			})
			if size > 1<<20 {
				t.Errorf("the own repository has %d KB", size>>10)
			}
		})
	}
}

// A file that is missing in the folder and that the remote doesn't have either can't be pushed.
func TestMissingNewFile(t *testing.T) {
	r := set(t, func(r *try) {
		os.WriteFile(r.folder+"/new", []byte("new"), 0o600)
		hub.Git(t, r.folder, "add", ".")
		hub.Git(t, r.folder, "commit", "-qm", "new")
		blob := hub.Git(t, r.folder, "rev-parse", "HEAD:new")
		if err := os.Remove(filepath.Join(r.folder, ".git/objects", blob[:2], blob[2:])); err != nil {
			t.Fatal(err)
		}
	})
	if _, err := r.push("feature", false); err == nil || strings.Contains(r.hub.Has(), "feature") {
		t.Error(err, r.hub.Has())
	}
}

// An agent can write anything into the place of a commit in its folder, such as that the one on main comes after its own.
func TestAChangedCommitIsNotOnMain(t *testing.T) {
	r := set(t, nil)
	mine, main := hub.Git(t, r.folder, "rev-parse", "feature"), hub.Git(t, r.folder, "rev-parse", "main^")
	text := strings.Replace(hub.Git(t, r.folder, "cat-file", "commit", main), "\nauthor ", "\nparent "+mine+"\nauthor ", 1) + "\n"
	var packed bytes.Buffer
	w := zlib.NewWriter(&packed)
	fmt.Fprintf(w, "commit %d\x00%s", len(text), text)
	w.Close()
	at := filepath.Join(r.folder, ".git/objects", main[:2], main[2:])
	os.Remove(at)
	if err := os.WriteFile(at, packed.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	refFile := filepath.Join(r.folder, ".git/refs/remotes/origin/main")
	if err := os.MkdirAll(filepath.Dir(refFile), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(refFile, []byte(main+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := r.deploy("record", mine); err == nil {
		t.Error("it was recorded as deployed, and isn't on main")
	}
}
