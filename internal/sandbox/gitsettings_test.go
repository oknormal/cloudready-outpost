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
