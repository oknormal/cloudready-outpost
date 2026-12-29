package sandbox

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// Behind a Gate, what somebody says yes to is a text. So nothing else that runs with it can come from the agent: a variable such as BASH_ENV has a shell start a
// script before its command, and PATH can lead to another program with the same name.

// startsMore are variables with which a shell, git or a language runs something that isn't in its command.
var startsMore = regexp.MustCompile(`(?i)^(BASH_ENV|ENV|BASH_FUNC_.*|PROMPT_COMMAND|SHELLOPTS|BASHOPTS|PS4|LD_.*|DYLD_.*|NODE_OPTIONS|NODE_PATH|PYTHON(STARTUP|PATH|HOME)|PERL5?(OPT|LIB|DB)|RUBY(OPT|LIB)|` +
	`_?JAVA(_TOOL)?_OPTIONS|(MAN|SYSTEMD_)?PAGER|EDITOR|VISUAL|BROWSER|LESS(OPEN|CLOSE)|PSMODULEPATH|PATHEXT|GIT_.*)$`)

// plainGit are those of git that only say where or how, and answers are values with which nothing is started.
var (
	plainGit = regexp.MustCompile(`(?i)^GIT_(DIR|WORK_TREE|INDEX_FILE|PREFIX|(AUTHOR|COMMITTER)_(NAME|EMAIL|DATE)|TERMINAL_PROMPT|OPTIONAL_LOCKS|CEILING_DIRECTORIES|TRACE.*|ADVICE|FLUSH|MERGE_AUTOEDIT)$`)
	calls    = regexp.MustCompile(`(?i)PAGER|EDITOR|VISUAL|ASKPASS`)
	nothing  = []string{"cat", "true", "false", ":", "echo"}
)

func starts(e string) bool {
	name, value, _ := strings.Cut(e, "=")
	return startsMore.MatchString(name) && !plainGit.MatchString(name) && value != "" && !(calls.MatchString(name) && slices.Contains(nothing, value))
}

// Shows says whether a variable, as NAME=value, belongs to what the person is asked about a command.
func Shows(e string) bool {
	_, is := ofPath(e)
	return is || starts(e)
}

// ofPath is the value when it is that variable.
func ofPath(e string) (string, bool) {
	name, value, _ := strings.Cut(e, "=")
	return value, strings.EqualFold(name, "PATH")
}

// given is what of these an agent starts with, from the person and from Outpost.
func given(env []string) []string {
	return slices.DeleteFunc(slices.Clone(env), func(e string) bool {
		_, is := ofPath(e)
		return !is && !starts(e)
	})
}

// asGiven takes away what the agent added to that.
func (in *inside) asGiven(env []string) (kept []string) {
	if in.Gate == "" {
		return env
	}
	var had []string
	for _, e := range in.Given {
		if dirs, is := ofPath(e); is {
			had = append(had, filepath.SplitList(dirs)...)
		}
	}
	for _, e := range env {
		if starts(e) {
			continue
		}
		if dirs, is := ofPath(e); is {
			name, _, _ := strings.Cut(e, "=")
			e = name + "=" + strings.Join(slices.DeleteFunc(filepath.SplitList(dirs), func(d string) bool {
				return !slices.Contains(had, d) && (!filepath.IsAbs(d) || within(d, in.Folder) || within(d, os.TempDir()) || within(d, in.Dir) && !strings.HasPrefix(d, filepath.Join(in.Dir, "shell")))
			}), string(filepath.ListSeparator))
		}
		kept = append(kept, e)
	}
	for _, e := range in.Given {
		if _, is := ofPath(e); !is {
			kept = append(kept, e)
		}
	}
	return kept
}
