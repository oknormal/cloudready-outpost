package sandbox

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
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

var gitPlaces = []string{".gitconfig", ".config/git/config"}

// inFile gives the settings in one file, without those that it includes.
func (b *box) inFile(file string) (string, error) {
	ctx, over := context.WithTimeout(context.Background(), 20*time.Second)
	defer over()
	cmd := exec.CommandContext(ctx, "git", "config", "--file", file, "--null", "--list")
	cmd.Dir = b.Dir
	hidden(cmd)
	list, err := cmd.Output()
	return string(list), err
}

// gitSettings makes these copies in Dir, and gives where each belongs in the home folder.
func (b *box) gitSettings() (places []string, err error) {
	for _, place := range gitPlaces {
		list, err := b.inFile(filepath.Join(b.Home, place))
		if err != nil { // The file isn't there, or git can't read it. It couldn't for the agent either
			continue
		}
		copied := b.gitCopy(place)
		if err := os.MkdirAll(filepath.Dir(copied), 0o700); err != nil {
			return nil, err
		}
		if err := os.WriteFile(copied, []byte(withoutLogins(list)), 0o600); err != nil {
			return nil, err
		}
		places = append(places, place)
	}
	return places, os.MkdirAll(b.gitCopy(""), 0o700)
}

func (b *box) gitCopy(place string) string { return filepath.Join(b.Dir, "git", place) }

// ofPerson are files of projects by which Git and SSH of the person go everywhere, because their own settings lead there, such as into a repository with
// their dotfiles. Outpost runs both outside of the sandbox, and these files can name programs.
func (b *box) ofPerson() (list []spot) {
	files := []string{filepath.Join(b.Home, ".ssh/config")}
	for _, place := range gitPlaces {
		files = append(files, filepath.Join(b.Home, place))
	}
	for i := 1; i < len(files); i++ { // What they include can include more. Whether it counts depends on the project, so all of it is meant
		if is, err := os.Stat(files[i]); err != nil || !is.Mode().IsRegular() {
			continue
		}
		settings, _ := b.inFile(files[i])
		for _, entry := range strings.Split(settings, "\x00") {
			key, p, _ := strings.Cut(entry, "\n")
			if !strings.HasPrefix(key, "include") || !strings.HasSuffix(key, ".path") || p == "" {
				continue
			}
			if rest, ok := strings.CutPrefix(p, "~/"); ok {
				p = filepath.Join(b.Home, rest)
			} else if !filepath.IsAbs(p) {
				p = filepath.Join(filepath.Dir(files[i]), p)
			}
			if p = filepath.Clean(p); !slices.Contains(files, p) && len(files) < 1000 {
				files = append(files, p)
			}
		}
	}
	opened, held := append([]string{b.Folder}, b.outside()...), []string{}
	for _, p := range files {
		dir, err := filepath.EvalSymlinks(filepath.Dir(p))
		if err != nil { // Nothing is there, and nothing can be held. Appeared lists it
			if top(opened, p) != "" {
				b.risky = append(b.risky, p)
			}
			continue
		}
		p = filepath.Join(dir, filepath.Base(p))
		if to, err := filepath.EvalSymlinks(p); err == nil {
			p = to
		}
		if top(opened, p) != "" && !folder(p) && !slices.Contains(held, p) {
			held = append(held, p)
			list = append(list, spot{base: filepath.Dir(p), dir: filepath.Dir(p), names: []string{filepath.Base(p)}})
		}
	}
	b.held = held
	return list
}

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
