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
// script before its command, HOME leads to other settings, and PATH to another program with the same name. Of what the agent changed, a command gets what is
// harmless, and what the gate allowed because it is a part of what the person sees, see Reaches. The rest is as if the agent hadn't set it.

var (
	// leads are variables with which a shell, git or a language runs or reads something that isn't in its command. Commands have those of the person and of Outpost.
	leads = regexp.MustCompile(`(?i)^(BASH_ENV|ENV|BASH_FUNC_.*|PROMPT_COMMAND|SHELLOPTS|BASHOPTS|PS4|IFS|SHELL|LD_.*|DYLD_.*|NODE_.*|NPM_.*|PYTHON.*|PERL.*|RUBY.*|_?JAVA.*|JDK_.*|.*PAGER|.*EDITOR|VISUAL|` +
		`BROWSER|LESS.*|PATHEXT|GIT_.*|HOME|XDG_.*|ZDOTDIR|MAKE.*|GNUMAKEFLAGS|GOENV|PIP_.*|UV_.*|.*(HOME|PATH|CONFIG|CONFIG_FILE|RC|FLAGS|OPTS|OPTIONS|_WRAPPER))$`)
	// free are those that say how something is written, or who writes it, whatever is in them. words are others with a word or a number.
	free  = regexp.MustCompile(`(?i)^(TERM|TERM_PROGRAM|TERM_PROGRAM_VERSION|COLORTERM|LANG|LANGUAGE|LC_.*|TZ|COLUMNS|LINES|PWD|OLDPWD|SHLVL|_|TMPDIR|TMP|TEMP|LS_COLORS|GIT_(AUTHOR|COMMITTER)_(NAME|EMAIL|DATE))$`)
	words = regexp.MustCompile(`(?i)^(NODE_ENV|AGENT|AI_AGENT|DEBIAN_FRONTEND|PYTHON(UNBUFFERED|DONTWRITEBYTECODE|IOENCODING|UTF8)|DOCKER_BUILDKIT|NPM_CONFIG_(YES|PROGRESS|FUND|AUDIT|UPDATE_NOTIFIER|COLOR)|` +
		`GIT_(TERMINAL_PROMPT|OPTIONAL_LOCKS|ADVICE|FLUSH|MERGE_AUTOEDIT))$`)
	// calls name a program, and nothing are those with which none starts.
	calls   = regexp.MustCompile(`(?i)PAGER|EDITOR|VISUAL|ASKPASS`)
	nothing = []string{"", "cat", "true", "false", ":", "echo"}
	word    = regexp.MustCompile(`^[\w.:-]{0,30}$`)
	// simple is a value of a free one with which nothing else starts, whatever a command makes of it.
	simple = regexp.MustCompile(`^[\w.:@+-]{0,80}$`)
	// turned is a value that only turns something on or off, or counts.
	turned = regexp.MustCompile(`(?i)^(\d{0,9}|true|false|yes|no|on|off)$`)
	// ofGit say where git works.
	ofGit = regexp.MustCompile(`(?i)^GIT_(DIR|WORK_TREE|INDEX_FILE)$`)
)

// harmless says whether a command can have this variable, as NAME=value, when the agent set it.
func harmless(e string) bool {
	name, value, _ := strings.Cut(e, "=")
	switch {
	case free.MatchString(name):
		return simple.MatchString(value)
	case words.MatchString(name):
		return word.MatchString(value)
	case calls.MatchString(name):
		return slices.Contains(nothing, value)
	}
	return !leads.MatchString(name) && turned.MatchString(value)
}

// Shows says whether a variable that comes with a command, as NAME=value, belongs to what the person is asked, where no Gate holds it back.
func Shows(e, command string) bool { return !harmless(e) && !Quiet(e, command) }

// Quiet says that one only says how something is written, or by whom, and that this command doesn't make anything else of it. It has it then, and nobody is
// asked about it.
func Quiet(e, command string) bool {
	name, _, _ := strings.Cut(e, "=")
	return free.MatchString(name) && !namedIn(name, command)
}

// Reaches is Shows behind a Gate: the command has it when somebody sees it. It is one that this command names, or that says where git works. Of the others it
// hears nothing.
func Reaches(e, command string) bool {
	name, _, _ := strings.Cut(e, "=")
	if ofGit.MatchString(name) {
		return true
	}
	return !harmless(e) && (free.MatchString(name) || !leads.MatchString(name)) && namedIn(name, command)
}

// ownOfShell are variables that a shell sets itself before its command runs.
var ownOfShell = regexp.MustCompile(`^(PWD|SHLVL)$`)

// namedIn says that a command can read this variable: it has its name in it, or takes the name from somewhere else, as in ${!x}.
func namedIn(name, command string) bool {
	return !ownOfShell.MatchString(name) && (strings.Contains(command, "${!") || strings.Contains(command, "(P") ||
		regexp.MustCompile(`(?i)(^|\W)`+regexp.QuoteMeta(name)+`(\W|$)`).MatchString(command))
}

func isPath(name string) bool { return strings.EqualFold(name, "PATH") }

// given is what commands have of the variables that an agent starts with, and same how the others are known again: their values can be logins, which aren't
// written anywhere.
func (in *inside) given(env []string) (given, same []string) {
	for _, e := range env {
		name, _, _ := strings.Cut(e, "=")
		switch {
		case !in.passes(name):
		case leads.MatchString(name) && !secretName.MatchString(name) && !strings.Contains(strings.ToUpper(name), "AUTH"):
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

// changed are the variables of the agent that the gate hears of.
func (in *inside) changed(env []string) (list []string) {
	for _, e := range env {
		name, _, _ := strings.Cut(e, "=")
		if in.passes(name) && !isPath(name) && !harmless(e) && !slices.Contains(in.Given, e) && !slices.Contains(in.Same, mark(e)) {
			list = append(list, e)
		}
	}
	return list
}

// asGiven takes away what the agent changed, but for what is harmless or was allowed.
func (in *inside) asGiven(env, allowed []string) (kept []string) {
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
		case harmless(e), slices.Contains(in.Same, mark(e)), slices.Contains(allowed, e):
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
