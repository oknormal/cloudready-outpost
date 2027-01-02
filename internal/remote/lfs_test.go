package remote

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/fake/hub"
)

// A branch gets to the remote with its files of Git LFS, or not at all.
func TestFilesOfLFS(t *testing.T) {
	if _, err := exec.LookPath("git-lfs"); err != nil {
		t.Skip("git-lfs isn't here")
	}
	sent, to, proxy := []string{}, (*url.URL)(nil), ""
	proxy = server(t, func(w http.ResponseWriter, q *http.Request) {
		switch {
		case strings.HasSuffix(q.URL.Path, "/shop.git/info/lfs/objects/batch"):
			var asked struct{ Objects []map[string]any }
			json.NewDecoder(q.Body).Decode(&asked)
			for _, o := range asked.Objects {
				o["actions"] = map[string]any{"upload": map[string]any{"href": fmt.Sprint(proxy, "/up/", o["oid"])}}
			}
			w.Header().Set("Content-Type", "application/vnd.git-lfs+json")
			json.NewEncoder(w).Encode(map[string]any{"transfer": "basic", "objects": asked.Objects})
		case strings.HasPrefix(q.URL.Path, "/up/"):
			text, _ := io.ReadAll(q.Body)
			sent = append(sent, string(text))
		case strings.Contains(q.URL.Path, "/info/lfs"):
			w.WriteHeader(http.StatusNotFound)
		default:
			(&httputil.ReverseProxy{Rewrite: func(p *httputil.ProxyRequest) { p.SetURL(to); p.Out.SetBasicAuth("sam", "pw") }}).ServeHTTP(w, q)
		}
	})
	add := func(r *try, name, text string) {
		os.WriteFile(r.folder+"/"+name, []byte(text), 0o600)
		hub.Git(t, r.folder, "add", ".")
		hub.Git(t, r.folder, "commit", "-qm", name)
	}
	r := set(t, func(r *try) {
		to, _ = url.Parse(strings.TrimSuffix(r.hub.Address, "/shop.git"))
		hub.Git(t, r.folder, "remote", "set-url", "origin", proxy+"/shop.git")
		hub.Git(t, r.folder, "lfs", "install", "--local")
		hub.Git(t, r.folder, "lfs", "track", "*.bin")
		add(r, "one.bin", "the first picture")
		add(r, "two.bin", "the second picture")
	})
	done, err := r.push("feature", false)
	if err != nil || len(sent) != 2 || !strings.Contains(strings.Join(sent, ","), "the first picture") || !strings.Contains(done.Text, " with 2 files of Git LFS.") {
		t.Fatal(done, err, sent)
	}
	r.then(done)
	// Only what is new, also when somebody else added to the branch of the remote meanwhile
	other := t.TempDir()
	hub.Git(t, other, "clone", "-q", "-b", "feature", "-c", "filter.lfs.smudge=", "-c", "filter.lfs.process=", "-c", "filter.lfs.required=false", r.hub.Folder+"/shop.git", ".")
	hub.Git(t, other, "commit", "-q", "--allow-empty", "-m", "of someone else")
	hub.Git(t, other, "push", "-q", "--no-verify", "origin", "feature")
	hub.Git(t, r.folder, "switch", "-qc", "more")
	add(r, "text.txt", "no picture")
	if done, err := r.push("more", false); err != nil || len(sent) != 2 || strings.Contains(done.Text, "LFS") {
		t.Error(done, err, sent)
	}

	refused := func(branch, why string) {
		t.Helper()
		if a, err := r.Push(t.Context(), "", "origin", branch, false); err == nil || !strings.Contains(err.Error(), "nothing was pushed") || !strings.Contains(err.Error(), why) {
			t.Error(a, err)
		}
	}
	// A link in the place of a file could lead to one that the agent can't read
	hub.Git(t, r.folder, "switch", "-qc", "link")
	add(r, "three.bin", "the third picture")
	id := strings.Fields(hub.Git(t, r.folder, "lfs", "ls-files", "-l", "-I", "three.bin"))[0]
	file := r.folder + "/.git/lfs/objects/" + id[:2] + "/" + id[2:4] + "/" + id
	secret := r.folder + "/../secret"
	os.WriteFile(secret, []byte("SECRET"), 0o600)
	os.Remove(file)
	os.Symlink(secret, file)
	refused("link", "isn't in .git/lfs/objects")
	os.Remove(file)
	os.WriteFile(file, []byte("something else"), 0o600)
	refused("link", "isn't in .git/lfs/objects")
	os.WriteFile(file, []byte("the third picture"), 0o600)
	program(t, "")
	refused("link", "git-lfs isn't installed")
	if len(sent) != 2 {
		t.Error(sent)
	}
}

func TestLFSOnAnotherServer(t *testing.T) {
	if _, err := exec.LookPath("git-lfs"); err != nil {
		t.Skip("git-lfs isn't here")
	}
	r := set(t, func(r *try) {
		hub.Git(t, r.folder, "lfs", "install", "--local")
		hub.Git(t, r.folder, "lfs", "track", "*.bin")
		os.WriteFile(r.folder+"/.lfsconfig", []byte("[lfs]\n\turl = https://files.example/shop\n"), 0o600)
		os.WriteFile(r.folder+"/one.bin", []byte("a picture"), 0o600)
		hub.Git(t, r.folder, "add", ".")
		hub.Git(t, r.folder, "commit", "-qm", "a picture")
	})
	if _, err := r.push("feature", false); err == nil || !strings.Contains(err.Error(), "on another server") {
		t.Error(err)
	}
}
