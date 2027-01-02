package remote

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/fake/hub"
)

func TestSameAddress(t *testing.T) {
	for address, want := range map[string]string{
		"https://github.com/sam/shop.git":               "https://github.com/sam/shop",
		"https://token:x@GitHub.com:443/sam/shop.git/":  "https://github.com/sam/shop",
		"http://github.com/sam/shop":                    "http://github.com/sam/shop",
		"https://git.example:8443/sam/shop":             "https://git.example:8443/sam/shop",
		"ssh://git@github.com:22/sam/shop.git":          "ssh://git@github.com/sam/shop",
		"git@GitHub.com:sam/shop.git":                   "git@github.com:sam/shop",
		"https://github.com/sam/shop.git/../other.git":  "https://github.com/sam/shop.git/../other",
		"https://github.com/sam/%2e%2e/evil/secret.git": "https://github.com/sam/%2e%2e/evil/secret",
	} {
		if got := Same(address); got != want {
			t.Errorf("%s: %s", address, got)
		}
	}
}

// Nothing may be sent to an address before somebody agreed to it: the login goes along, and a server of this computer would get the request.
func TestNothingIsSentBeforeTheYes(t *testing.T) {
	sent := 0
	other := server(t, func(w http.ResponseWriter, q *http.Request) { sent++; http.NotFound(w, q) })
	on := server(t, func(w http.ResponseWriter, q *http.Request) {
		http.Redirect(w, q, other+q.URL.RequestURI(), http.StatusFound)
	})
	r := set(t, func(r *try) {
		hub.Git(t, r.folder, "remote", "add", "other", other+"/a.git")
		hub.Git(t, r.folder, "remote", "add", "on", on+"/a.git")
		hub.Git(t, r.folder, "remote", "set-url", "origin", other+"/shop.git")
	})
	var asked []string
	r.Ask(func(_ context.Context, address string, use Use) (bool, error) {
		asked = append(asked, string(use.Permission)+" "+use.Exact)
		return false, errors.New("no")
	})
	for name, do := range map[string]func() error{
		"push":      func() error { _, err := r.Push(t.Context(), "", "other", "feature", false); return err },
		"fetch":     func() error { _, err := r.Fetch(t.Context(), "", "other"); return err },
		"may fetch": func() error { return r.MayFetch(t.Context(), "", "other") },
		"pull request": func() error {
			_, err := r.PullRequest(t.Context(), "", "other", "feature", "", "x", "", false)
			return err
		},
		"merge":        func() error { _, err := r.Merge(t.Context(), "", "other", 1, ""); return err },
		"deploy":       func() error { _, err := r.deploy("acquire", strings.Repeat("1", 40)); return err },
		"deploy, read": func() error { _, err := r.deploy("read-prod", ""); return err },
	} {
		asked = nil
		if err := do(); name != "pull request" && name != "merge" && (err == nil || err.Error() != "no" || len(asked) != 1) || sent > 0 {
			t.Errorf("%s: %v, asked %q, %d requests", name, err, asked, sent)
		}
	}
}
