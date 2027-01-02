package remote

import (
	"os"
	"strings"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/fake/hub"
)

// Somebody with two accounts has the key of their work for the projects of their work only. git uses it there, and so does Outpost.
func TestSettingsForSomeProjects(t *testing.T) {
	home := ""
	says := func(what string) string { return "\tsshCommand = \"echo the key of " + what + " >&2; false\"\n" }
	r := set(t, func(r *try) {
		home = os.Getenv("HOME")
		f, err := os.OpenFile(home+"/.gitconfig", os.O_APPEND|os.O_WRONLY, 0)
		if err != nil {
			t.Fatal(err)
		}
		f.WriteString("[core]\n" + says("every day") + "[includeIf \"gitdir:" + home + "/dev/\"]\n\tpath = " + home + "/work.cfg\n" +
			"[includeIf \"hasconfig:remote.*.url:git@two.invalid:*/**\"]\n\tpath = " + home + "/two.cfg\n")
		f.Close()
		os.WriteFile(home+"/two.cfg", []byte("[core]\n"+says("number two")), 0o600)
		hub.Git(t, r.folder, "remote", "add", "ssh", "git@one.invalid:sam/shop.git")
		hub.Git(t, r.folder, "remote", "add", "two", "git@two.invalid:sam/shop.git")
		// What is in the repository itself doesn't count
		hub.Git(t, r.folder, "config", "http.proxy", "http://127.0.0.1:1")
	})
	uses := func(remote, key string) {
		t.Helper()
		if _, err := r.Fetch(t.Context(), "", remote); err == nil || !strings.Contains(err.Error(), "the key of "+key) {
			t.Errorf("not the key of %s: %v", key, err)
		}
	}
	uses("ssh", "every day")
	os.WriteFile(home+"/work.cfg", []byte("[core]\n"+says("work")+"[credential \"https://a=b.example\"]\n\thelper =\n\thelper = two\n[user]\n\tname = Sam\n"), 0o600)
	uses("ssh", "work")
	if _, err := r.Push(t.Context(), "", "ssh", "feature", false); err == nil || !strings.Contains(err.Error(), "the key of work") {
		t.Error(err)
	}
	all := r.only(t.Context(), r.repositories[0])
	if len(all) != 3 || all[1] != (setting{"credential.https://a=b.example.helper", ""}) || all[2].value != "two" {
		t.Errorf("%q", all)
	}
	if _, err := r.push("feature", false); err != nil {
		t.Error("a setting of the repository counts", err)
	}

	// For one address only
	os.Remove(home + "/work.cfg")
	uses("two", "number two")
	uses("ssh", "every day")

	// An agent can write a file in its folder
	os.WriteFile(r.folder+"/work.cfg", []byte("[core]\n"+says("an agent")), 0o600)
	os.Symlink(r.folder+"/work.cfg", home+"/work.cfg")
	uses("ssh", "every day")
}
