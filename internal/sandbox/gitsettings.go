package sandbox

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// People write logins into their settings for Git, such as a token in url.<address>.insteadOf, which is what guides for private modules say. Agents need
// the rest of these settings, so they get copies without what is a login, or looks like one. Comments aren't in there either.

var (
	loginName = regexp.MustCompile(`(?i)token|secret|pass|credential|extraheader|cookie|(api|access|private)-?key`)
	// An address with a user in it, because a token can stand there alone, a user with a password, a header, what a credential helper says, and keys of known services
	loginText = regexp.MustCompile(`(?i)https?://[^/\s]*@|[^/\s:@]+:[^/\s@]+@|authorization:|passw(or)?d\s*[=:]|\b(gh[pousr]_|github_pat_|glpat-)`)
)

// gitSettings makes these copies in Dir, and gives where each belongs in the home folder.
func (b *box) gitSettings() (places []string, err error) {
	for _, place := range []string{".gitconfig", ".config/git/config"} {
		ctx, over := context.WithTimeout(context.Background(), 20*time.Second)
		cmd := exec.CommandContext(ctx, "git", "config", "--file", filepath.Join(b.Home, place), "--null", "--list")
		cmd.Dir = b.Dir
		hidden(cmd)
		list, err := cmd.Output()
		over()
		if err != nil { // The file isn't there, or git can't read it. It couldn't for the agent either
			continue
		}
		copied := b.gitCopy(place)
		if err := os.MkdirAll(filepath.Dir(copied), 0o700); err != nil {
			return nil, err
		}
		if err := os.WriteFile(copied, []byte(withoutLogins(string(list))), 0o600); err != nil {
			return nil, err
		}
		places = append(places, place)
	}
	return places, os.MkdirAll(b.gitCopy(""), 0o700)
}

func (b *box) gitCopy(place string) string { return filepath.Join(b.Dir, "git", place) }

// withoutLogins writes settings again that "git config --null --list" gave.
func withoutLogins(list string) string {
	var text strings.Builder
	inside := strings.NewReplacer(`\`, `\\`, `"`, `\"`)
	value := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`, "\t", `\t`, "\b", `\b`)
	for _, entry := range strings.Split(strings.TrimSuffix(list, "\x00"), "\x00") {
		key, is, has := strings.Cut(entry, "\n")
		first, last := strings.Index(key, "."), strings.LastIndex(key, ".")
		if first < 0 || loginName.MatchString(key[last+1:]) || loginText.MatchString(key) || loginText.MatchString(is) {
			continue
		}
		section := key[:first]
		if first < last {
			section += ` "` + inside.Replace(key[first+1:last]) + `"`
		}
		fmt.Fprintf(&text, "[%s]\n\t%s", section, key[last+1:])
		if has { // Without a value it is true
			text.WriteString(` = "` + value.Replace(is) + `"`)
		}
		text.WriteString("\n")
	}
	return text.String()
}
