package sandbox

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestSettingsWithoutLogins(t *testing.T) {
	file := filepath.Join(t.TempDir(), "settings")
	list := func(text string) []string {
		t.Helper()
		if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		out, err := exec.Command("git", "config", "--file", file, "--null", "--list").Output()
		if err != nil {
			t.Fatal(err, text)
		}
		return strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00")
	}
	const stay = `[user]
	name = Te \"st\" \\ ü
	email = t@example.com
	signingKey = ABCD
[core]
	editor = "C:\\Program Files\\x.exe" -w
	bare
[alias]
	lg = "log --format=\"%h	%s\" ; short\n # no comment "
[url "ssh://git@github.com/"]
	insteadOf = https://github.com/
	insteadOf = github:
[url "https://mirror.example.com/a \"b\" \\ c/"]
	insteadOf = https://example.com/
[http "https://git.example.com/"]
	sslCAInfo = /etc/company.pem
[http]
	proxy = http://proxy:3128
	postBuffer = 1000000
[credential]
	helper =
	helper = store
[include]
	path = ~/.gitconfig.work
[branch "a.b"]
	description = first\nsecond
`
	const logins = `# an old one: ghp_SECRET0
[url "https://x:SECRET1@github.com/"]
	insteadOf = https://github.com/
[url "https://SECRET2@github.com/"]
	insteadOf = https://github.com/me/
[http "https://git.example.com/"]
	extraHeader = Authorization: Basic SECRET3
[http]
	proxy = me:SECRET4@proxy:3128
[github]
	token = SECRET5
	oauth-token = SECRET6
[sendemail]
	smtpPass = SECRET7
[credential]
	helper = "!f() { echo username=me; echo password=SECRET8; }; f"
[alias]
	mine = "!curl -H 'Authorization: token SECRET9' https://api.github.com"
`
	all := withoutLogins(strings.Join(list(stay+logins), "\x00") + "\x00")
	if strings.Contains(all, "SECRET") {
		t.Error("a login stays:", all)
	}
	if want, got := list(stay), list(all); !slices.Equal(got, want) {
		t.Errorf("git reads\n%q, and not\n%q", got, want)
	}
	if got := withoutLogins(""); got != "" {
		t.Error("of nothing:", got)
	}
}

// Somebody has their dotfiles in the folder of a product, and settings for the projects in it beside them.
func TestSettingsOfThePersonInTheFolder(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dev := filepath.Join(home, "dev")
	for name, text := range map[string]string{
		"dev/dotfiles/gitconfig":    "[include]\n\tpath = ~/dev/always\n\tpath = .config/more\n[includeIf \"gitdir:~/dev/\"]\n\tpath = ~/dev/.gitconfig\n[core]\n\tpath = ~/dev/code\n",
		"dev/always":                "[include]\n\tpath = other\n\tpath = always\n",
		"dev/other":                 "",
		"dev/code":                  "",
		"dev/dotfiles/git/config":   "[include]\n\tpath = ~/dev/gone/settings\n\tpath = ~/dev\n",
		"dev/dotfiles/ssh/config":   "",
		".config/more":              "[include]\n\tpath = ~/dev/always\n",
		"dev/dotfiles/ssh/unneeded": "",
	} {
		p := filepath.Join(home, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for at, to := range map[string]string{".gitconfig": "gitconfig", ".config/git": "git", ".ssh": "ssh"} {
		if err := os.Symlink(filepath.Join(dev, "dotfiles", to), filepath.Join(home, at)); err != nil {
			t.Skip(err) // Windows wants rights for it
		}
	}
	b := &box{inside: inside{Dir: home, Home: home, Folder: dev}}
	spots := b.ofPerson()
	want := []string{}
	for _, name := range []string{"dotfiles/ssh/config", "dotfiles/gitconfig", "dotfiles/git/config", "always", ".gitconfig", "other"} {
		want = append(want, filepath.Join(dev, name))
	}
	slices.Sort(want)
	if got := slices.Sorted(slices.Values(b.Held())); !slices.Equal(got, want) || len(spots) != len(want) {
		t.Errorf("held are %q and not %q", got, want)
	}
	if missing := []string{filepath.Join(dev, "gone/settings")}; !slices.Equal(b.risky, missing) {
		t.Errorf("missing is %q and not %q", b.risky, missing)
	}
}
