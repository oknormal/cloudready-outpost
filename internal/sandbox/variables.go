package sandbox

import (
	"crypto/sha256"
	"encoding/hex"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// Behind a Gate, what somebody says yes to is a text. So nothing else that runs with it can come from the agent: a variable such as BASH_ENV has a shell start a
// script before its command, HOME leads to other settings, and PATH to another program with the same name. Of what the agent changed, a command only gets what
// can't do that. It hears of no other change.

var (
	// leads are variables with which a shell, git or a language runs or reads something that isn't in its command. Commands have those of the person and of Outpost.
	leads = regexp.MustCompile(`(?i)^(BASH_ENV|ENV|BASH_FUNC_.*|PROMPT_COMMAND|SHELLOPTS|BASHOPTS|PS4|IFS|SHELL|LD_.*|DYLD_.*|NODE_.*|NPM_.*|PYTHON.*|PERL.*|RUBY.*|_?JAVA.*|JDK_.*|.*PAGER|.*EDITOR|VISUAL|` +
		`BROWSER|LESS.*|AWS_.*|AZURE_.*|GOOGLE_.*|CLOUDSDK_.*|KUBE.*|DOCKER_.*|.*PROFILE|PATHEXT|GIT_.*|HOME|XDG_.*|ZDOTDIR|.*(HOME|PATH|CONFIG|RC|DIR|FLAGS|OPTS|OPTIONS))$`)
	// free are those that say how something is written, or who writes it, whatever is in them. GIT_DIR is a part of what the gate hears, see Command.GitFolder.
	free = regexp.MustCompile(`(?i)^(TERM|TERM_PROGRAM|TERM_PROGRAM_VERSION|COLORTERM|LANG|LANGUAGE|LC_.*|TZ|CI|NO_COLOR|FORCE_COLOR|CLICOLOR|CLICOLOR_FORCE|COLUMNS|LINES|PWD|OLDPWD|SHLVL|_|TMPDIR|TMP|TEMP|` +
		`LS_COLORS|NODE_ENV|GIT_(DIR|WORK_TREE|INDEX_FILE|PREFIX|CEILING_DIRECTORIES|(AUTHOR|COMMITTER)_(NAME|EMAIL|DATE)|TERMINAL_PROMPT|OPTIONAL_LOCKS|ADVICE|FLUSH|MERGE_AUTOEDIT))$`)
	// calls name a program, and nothing are those with which none starts.
	calls   = regexp.MustCompile(`(?i)PAGER|EDITOR|VISUAL|ASKPASS`)
	nothing = []string{"", "cat", "true", "false", ":", "echo"}
	// short is a value that is no path and no code.
	short = regexp.MustCompile(`^[\w.,:+@%=-]{0,80}$`)
)

// harmless says whether a command can have this variable, as NAME=value, when the agent set it.
func harmless(e string) bool {
	name, value, _ := strings.Cut(e, "=")
	switch {
	case free.MatchString(name):
		return true
	case calls.MatchString(name):
		return slices.Contains(nothing, value)
	}
	return !leads.MatchString(name) && short.MatchString(value)
}

// Shows says whether a variable that comes with a command, as NAME=value, belongs to what the person is asked. Behind a Gate, no such one reaches it.
func Shows(e string) bool {
	name, _, _ := strings.Cut(e, "=")
	return !harmless(e) || slices.Contains([]string{"GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE"}, strings.ToUpper(name))
}

func isPath(name string) bool { return strings.EqualFold(name, "PATH") }

// given is what commands have of the variables that an agent starts with, and same how the others are known again: their values can be logins, which aren't
// written anywhere.
func (in *inside) given(env []string) (given, same []string) {
	for _, e := range env {
		name, _, _ := strings.Cut(e, "=")
		switch {
		case !in.passes(name):
		case leads.MatchString(name) && !secretName.MatchString(name):
			given = append(slices.DeleteFunc(given, func(was string) bool { is, _, _ := strings.Cut(was, "="); return strings.EqualFold(is, name) }), e) // the last one counts
		default:
			same = append(same, mark(e))
		}
	}
	return given, same
}

func mark(e string) string {
	sum := sha256.Sum256([]byte(e))
	return hex.EncodeToString(sum[:])
}

// asGiven takes away what the agent changed, but for what is harmless.
func (in *inside) asGiven(env []string) (kept []string) {
	if in.Gate == "" {
		return env
	}
	has := func(list []string, name string) bool {
		return slices.ContainsFunc(list, func(e string) bool { is, _, _ := strings.Cut(e, "="); return strings.EqualFold(is, name) })
	}
	path := ""
	for _, e := range env {
		name, value, _ := strings.Cut(e, "=")
		switch {
		case isPath(name):
			path = value
		case harmless(e), slices.Contains(in.Same, mark(e)):
			kept = append(kept, e)
		}
	}
	for _, e := range in.Given {
		name, value, _ := strings.Cut(e, "=")
		if isPath(name) {
			dirs := filepath.SplitList(value)
			for _, d := range filepath.SplitList(path) { // such as one with programs that the agent brings along
				if at, ok := lasting(d); ok && !slices.Contains(dirs, d) {
					dirs = append(dirs, at)
				}
			}
			e = name + "=" + strings.Join(dirs, string(filepath.ListSeparator))
		} else if has(kept, name) {
			continue
		}
		kept = append(kept, e)
	}
	return kept
}
