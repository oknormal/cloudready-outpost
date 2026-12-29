package commands

import (
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

// quiet are long options of shells that only change where settings come from.
var quiet = []string{"--login", "--norc", "--noprofile", "--posix"}

// Started gives the text of a command from the program that an agent starts for it, so that it can be looked at and shown: what comes after -c for a shell, and
// otherwise the program with its arguments. It isn't ok when the shell would read its commands from its input, where nobody sees them. What only has the name of
// a shell is a program like any other.
func Started(argv []string) (text string, ok bool) {
	if len(argv) == 0 {
		return "", false
	}
	name := program(path.Base(strings.ReplaceAll(argv[0], `\`, "/")))
	switch {
	case !ordinary(argv[0]):
		return Written(argv)
	case name == "pwsh" || name == "powershell":
		return startedPowerShell(argv)
	case name == "cmd": // see Prompt
		if len(argv) != 3 || argv[1] != "/c" {
			return "", false
		}
		return argv[2], true
	}
	if slices.Contains(shells, name) {
		inline, file := false, false
		rest := argv[1:]
		for i := 0; i < len(rest) && !file; i++ {
			a := rest[i]
			switch {
			case slices.Contains(quiet, a):
			case strings.HasPrefix(a, "--") && a != "--": // it can have a value
				file = true
			case len(a) > 1 && (a[0] == '-' || a[0] == '+') && a != "--":
				if strings.Contains(a, "s") && a[0] == '-' {
					return "", false
				}
				inline = inline || a[0] == '-' && strings.Contains(a, "c")
				if strings.ContainsAny(a, "oO") {
					i++
				}
			case a == "-" || a == "--":
			case inline && i == len(rest)-1:
				return a, true
			default:
				file = true
			}
		}
		if !file {
			return "", false
		}
	}
	return Written(argv)
}

// Unwrapped is Started for one that an agent tells of as a line, such as "bash -lc 'ls'". What isn't only that stays as it is.
func Unwrapped(line string) string {
	file, err := syntax.NewParser(syntax.Variant(syntax.LangBash), syntax.KeepComments(true)).Parse(strings.NewReader(line), "")
	if err != nil || len(file.Stmts) != 1 || len(file.Last) > 0 || len(file.Stmts[0].Comments) > 0 {
		return line
	}
	one := file.Stmts[0]
	call, ok := one.Cmd.(*syntax.CallExpr)
	if !ok || len(call.Assigns)+len(one.Redirs) > 0 || one.Background || one.Negated || one.Coprocess {
		return line
	}
	argv := words(call.Args)
	if len(argv) == 0 || slices.Contains(argv, unknown) || !slices.Contains(shells, program(path.Base(argv[0]))) {
		return line
	}
	if text, ok := Started(argv); ok {
		return text
	}
	return line
}

// Written is a program with its arguments, as somebody would type it. Its folder is only left out when the name alone starts the same one.
func Written(argv []string) (string, bool) {
	words := make([]string, len(argv))
	for i, a := range argv {
		if i == 0 && ordinary(a) {
			a = path.Base(a)
		}
		word, err := syntax.Quote(a, syntax.LangBash)
		if err != nil {
			return "", false
		}
		words[i] = word
	}
	return strings.Join(words, " "), len(words) > 0
}

// Quoted are words as somebody would type them behind a command.
func Quoted(words []string) (string, bool) {
	quoted := make([]string, len(words))
	for i, w := range words {
		q, err := syntax.Quote(w, syntax.LangBash)
		if err != nil {
			return "", false
		}
		quoted[i] = q
	}
	return strings.Join(quoted, " "), true
}

// Lone says that a text is only the name of a program.
func Lone(text string) bool {
	return !strings.ContainsAny(text, " \t\r\n;|&<>()$`\"'") && (onWindows || !strings.Contains(text, `\`))
}

// IsShell says that this is a shell, by its name or as the system has it.
func IsShell(program string) bool {
	name := path.Base(strings.ReplaceAll(program, `\`, "/"))
	if onWindows {
		name = strings.TrimSuffix(strings.ToLower(name), ".exe")
	}
	return ordinary(program) && (slices.Contains(shells, name) || name == "pwsh" || name == "powershell" || name == "cmd")
}

// Has says that all that needs a permission in the other one is in this one too.
func (f Found) Has(o Found) bool {
	return (f.Push || !o.Push) && (f.PullRequest || !o.PullRequest) && (f.Merge || !o.Merge) && (f.Deploy || !o.Deploy) && (f.Commit || !o.Commit)
}

// Having is a command with variables in front, each as NAME=value.
func Having(env []string, command string) string {
	var b strings.Builder
	for _, e := range env {
		name, value, _ := strings.Cut(e, "=")
		quoted, err := syntax.Quote(value, syntax.LangBash)
		if err != nil {
			quoted = strconv.Quote(value)
		}
		b.WriteString(name + "=" + quoted + " ")
	}
	return b.String() + command
}

// plain are settings of git that can't name a program.
var plain = regexp.MustCompile(`^([A-Za-z0-9.]+=(true|false|input|auto|[0-9]+|/dev/null)|safe\.bareRepository=(explicit|all))$`)

// starts are those that name one with any value, such as true, which is a program too.
var starts = regexp.MustCompile(`(?i)^(diff\.external|core\.(pager|editor|sshcommand|askpass|gitproxy|hookspath|alternaterefscommand)|sequence\.editor|gpg\.|credential\.|pager\.|alias\.|filter\.|(diff|merge)tool\.|diff\..*\.(command|textconv)|merge\..*\.driver|interactive\.difffilter|uploadpack\.|ssh\.)`)

// facts are scripts of the system that only say what this computer is. Programs ask them once they start.
var facts = []string{"/usr/bin/lsb_release", "/bin/lsb_release"}

// factsThere are the same as commands of cmd.exe.
var factsThere = []string{"ver", "chcp"}

// Facts says that a shell runs one of those, and nothing else.
func Facts(argv []string) bool {
	if len(argv) == 3 && argv[0] == "cmd" && argv[1] == "/c" {
		return slices.Contains(factsThere, strings.ToLower(strings.TrimSpace(argv[2])))
	}
	return len(argv) > 1 && ordinary(argv[0]) && slices.Contains(shells, program(path.Base(argv[0]))) && slices.Contains(facts, argv[1])
}

// looks are commands of git that only look at what is there, besides those of git.
var looks = []string{"symbolic-ref", "diff-files", "diff-index", "diff-tree", "cat-file", "check-ignore", "check-attr", "var"}

// In is where a path leads that something in this folder names. On Windows it can begin at the top without saying its drive, or say only that.
func In(folder, path string) string {
	drive := filepath.VolumeName(path)
	switch top := strings.HasPrefix(filepath.ToSlash(path), "/"); {
	case filepath.IsAbs(path):
		return filepath.Clean(path)
	case drive != "" && !strings.EqualFold(drive, filepath.VolumeName(folder)):
		return filepath.Clean(drive + string(filepath.Separator) + path[len(drive):])
	case drive != "":
		return In(folder, path[len(drive):])
	case top:
		return filepath.Clean(filepath.VolumeName(folder) + path)
	}
	return filepath.Join(folder, path)
}

// Climbs says that one of these paths, each from the one before it, has ".." behind the name of a folder. When that is a link, systems go up from where it leads,
// and the text of the path says something else.
func Climbs(paths ...string) bool {
	down := false
	for _, p := range paths {
		if runtime.GOOS == "windows" {
			p = strings.ReplaceAll(p, ":", "/")
		}
		for _, part := range strings.Split(filepath.ToSlash(p), "/") {
			if part == ".." && down {
				return true
			}
			down = down || part != ".." && part != "." && part != ""
		}
	}
	return false
}

// Git is about git as a program starts it, without a shell. It gives the folder that it is told to go to and the one with the repository, when these are named, and
// whether git only reads there. It isn't ok for any other program, when an option in front could make git start one, and when it isn't clear where one of them leads.
func Git(argv []string) (in, folder string, reads, ok bool) {
	if len(argv) == 0 || path.Base(argv[0]) != "git" || !ordinary(argv[0]) {
		return "", "", false, false
	}
	args, into := argv[1:], []string{}
	for len(args) > 0 && strings.HasPrefix(args[0], "-") {
		name, value, joined := strings.Cut(args[0], "=")
		used := 1
		switch name {
		case "--no-pager", "-P", "--no-optional-locks", "--version":
			if joined {
				return "", "", false, false
			}
		case "--git-dir", "--work-tree", "-C", "-c":
			if !joined {
				if len(args) < 2 {
					return "", "", false, false
				}
				value, used = args[1], 2
			}
			switch name {
			case "--git-dir":
				if folder = value; Climbs(value) {
					return "", "", false, false
				}
			case "-C":
				if into = append(into, value); joined || Climbs(into...) {
					return "", "", false, false
				}
				in = In(in, value)
			case "-c":
				if joined || (!plain.MatchString(value) || starts.MatchString(value) && !strings.HasSuffix(value, "=/dev/null")) {
					return "", "", false, false
				}
			}
		default:
			return "", "", false, false
		}
		args = args[used:]
	}
	if len(args) == 0 {
		return in, folder, true, true
	}
	sub, rest := args[0], args[1:]
	switch {
	case slices.Contains([]string{"fetch", "ls-remote"}, sub): // they go to a remote
	case sub == "symbolic-ref":
		names := slices.DeleteFunc(slices.Clone(rest), func(a string) bool { return slices.Contains([]string{"-q", "--quiet", "--short"}, a) })
		reads = len(names) == 1 && !strings.HasPrefix(names[0], "-")
	case sub == "config": // the name of a setting without a value, or an option that says so
		rest = slices.DeleteFunc(slices.Clone(rest), func(a string) bool {
			return slices.Contains([]string{"--global", "--local", "--system", "--worktree", "--null", "-z", "--includes", "--no-includes", "--show-origin", "--show-scope"}, a)
		})
		reads = len(rest) == 1 && (!strings.HasPrefix(rest[0], "-") && strings.Contains(rest[0], ".") || rest[0] == "--list" || rest[0] == "-l") ||
			len(rest) == 2 && slices.Contains([]string{"--get", "--get-all", "--get-regexp", "get"}, rest[0]) && !strings.HasPrefix(rest[1], "-")
	case slices.Contains(looks, sub):
		reads = !slices.ContainsFunc(rest, oddOption) && !starting(rest, "--filters")
	default:
		f := git(args)
		reads = f.Read && !f.Push && !f.Commit && !f.Work && !f.Other
	}
	return in, folder, reads, true
}
