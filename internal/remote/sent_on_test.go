package remote

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/fake/hub"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
)

func server(t *testing.T, answer http.HandlerFunc) string {
	s := httptest.NewServer(answer)
	t.Cleanup(s.Close)
	return s.URL
}

// A server answers the look by itself, and sends the push on to the default branch of another repository that the person can write to.
func TestAPushThatIsSentElsewhere(t *testing.T) {
	to := ""
	other := server(t, func(w http.ResponseWriter, q *http.Request) {
		if q.URL.Query().Get("service") == "git-upload-pack" {
			w.Header().Set("Content-Type", "application/x-git-upload-pack-advertisement")
			line := func(s string) string { return fmt.Sprintf("%04x%s", len(s)+4, s) }
			id := strings.Repeat("1", 40)
			fmt.Fprint(w, line("# service=git-upload-pack\n")+"0000"+line(id+" HEAD\x00symref=HEAD:refs/heads/other agent=x\n")+line(id+" refs/heads/other\n")+"0000")
			return
		}
		http.Redirect(w, q, to+"/info/refs?"+q.URL.RawQuery, http.StatusFound)
	})
	r := set(t, func(r *try) {
		hub.Git(t, r.folder, "branch", "trunk", "feature")
		hub.Git(t, r.hub.Folder+"/shop.git", "branch", "trunk", "main")
		hub.Git(t, r.hub.Folder+"/shop.git", "symbolic-ref", "HEAD", "refs/heads/trunk")
		hub.Git(t, r.folder, "remote", "add", "other", other+"/sam/demo.git")
	})
	to = r.hub.Address
	a, err := r.Push(t.Context(), "", "other", "trunk", false)
	if err != nil {
		t.Fatal(err)
	}
	before := r.hub.Has()
	if _, err := a.Do(t.Context()); err == nil || r.hub.Has() != before {
		t.Errorf("%s changed with the permission %s: %s", r.hub.Address, a.Permission, r.hub.Has())
	}
}

// Many addresses are sent on: from http to https, from www.github.com, or one of GitLab without .git. They work, and the person sees where it goes.
func TestAnAddressThatIsSentOn(t *testing.T) {
	to := ""
	old := server(t, func(w http.ResponseWriter, q *http.Request) {
		http.Redirect(w, q, to+strings.TrimPrefix(q.URL.Path, "/shop")+"?"+q.URL.RawQuery, http.StatusMovedPermanently)
	})
	r := set(t, func(r *try) {
		hub.Git(t, r.folder, "remote", "add", "old", old+"/shop")
		hub.Git(t, r.folder, "remote", "set-url", "origin", old+"/shop")
	})
	to = r.hub.Address
	a, err := r.Push(t.Context(), "", "old", "main", false)
	if err != nil {
		t.Fatal(err)
	}
	if a.Permission != protocol.AskedPushMain || !strings.Contains(a.Exact, r.hub.Address) || strings.Contains(a.Exact, old) {
		t.Error(a.Permission, a.Exact)
	}
	if done, err := a.Do(t.Context()); err != nil || r.hub.Has() != "main:second" || !strings.Contains(done.Text, r.hub.Address) {
		t.Error(err, r.hub.Has(), done.Text)
	}
	if done, err := r.Fetch(t.Context(), "", "old"); err != nil || len(done.Files) == 0 {
		t.Error(done, err)
	}
	oid := r.holder(`{"host":"first"}`)
	action, err := r.Deploy(t.Context(), r.folder, "acquire", oid)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(action.Exact, r.hub.Address) {
		t.Error(action.Exact)
	}
	if _, err := action.Do(t.Context()); err != nil {
		t.Error(err)
	}
	if read, err := r.deploy("read-turn", ""); err != nil || read.Holder == nil || read.Holder.SHA != oid {
		t.Error(read, err)
	}
}

// What a server answers that only this computer reaches is nothing for the agent.
func TestSentOnToAServerOfThisComputer(t *testing.T) {
	here := server(t, func(w http.ResponseWriter, q *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		w.WriteHeader(http.StatusInternalServerError)
		fmt.Fprint(w, "token=abc123\n")
	})
	on := server(t, func(w http.ResponseWriter, q *http.Request) {
		http.Redirect(w, q, here+"/admin?x=/info/refs&service=git-upload-pack", http.StatusFound)
	})
	r := set(t, func(r *try) { hub.Git(t, r.folder, "remote", "add", "on", on+"/a") })
	_, fetched := r.Fetch(t.Context(), "", "on")
	_, pushed := r.Push(t.Context(), "", "on", "feature", false)
	for _, err := range []error{fetched, pushed} {
		if err == nil || strings.Contains(err.Error(), "abc123") || !strings.Contains(err.Error(), "sends git on") {
			t.Error(err)
		}
	}
}

func TestTheLoginStaysOnItsServer(t *testing.T) {
	for _, c := range [][3]string{
		{"https://git.example/a.git", "http://sam:pw@git.example/a", "https://sam:pw@git.example/a.git"},
		{"https://git.example/a.git", "https://sam:pw@git.example/a", "https://sam:pw@git.example/a.git"},
		{"http://git.example/a.git", "https://sam:pw@git.example/a", "http://git.example/a.git"},
		{"https://other.example/a.git", "https://sam:pw@git.example/a", "https://other.example/a.git"},
		{"https://git.example/a.git", "https://git.example/a", "https://git.example/a.git"},
	} {
		if got := withLogin(c[0], c[1]); got != c[2] {
			t.Errorf("%s from %s: %s", c[0], c[1], got)
		}
	}
}
