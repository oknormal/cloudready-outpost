package remote

import (
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/fake/hub"
)

// A server that an agent chose wants a login. Nobody is asked for one, and no program of the person gives theirs.
func TestNoPasswordForAnotherServer(t *testing.T) {
	for _, way := range []string{"SSH_ASKPASS", "GIT_ASKPASS", "core.askPass"} {
		t.Run(way, func(t *testing.T) {
			got := ""
			other := server(t, func(w http.ResponseWriter, q *http.Request) {
				if u, p, has := q.BasicAuth(); has {
					got = u + ":" + p
				}
				w.Header().Set("WWW-Authenticate", `Basic realm="GitHub"`)
				w.WriteHeader(http.StatusUnauthorized)
			})
			bin := t.TempDir()
			os.WriteFile(bin+"/ask", []byte("#!/bin/sh\necho \"$1\" >> "+bin+"/asked\ncase \"$1\" in User*) echo sam;; *) echo the-token;; esac\n"), 0o700)
			r := set(t, func(r *try) {
				hub.Git(t, r.folder, "remote", "add", "other", other+"/sam/shop.git")
				if strings.HasPrefix(way, "core.") {
					hub.Git(t, r.folder, "config", "--global", way, bin+"/ask")
				} else {
					t.Setenv(way, bin+"/ask")
				}
			})
			_, err := r.Fetch(t.Context(), "", "other")
			if asked, _ := os.ReadFile(bin + "/asked"); err == nil || len(asked) > 0 || got != "" {
				t.Errorf("the agent hears %v, the person is asked %q, and the other server has %q", err, asked, got)
			}
		})
	}
}
