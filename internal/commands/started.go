package commands

import (
	"path"
	"regexp"
	"slices"
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

// quiet are long options of shells that only change where settings come from.
var quiet = []string{"--login", "--norc", "--noprofile", "--posix"}

// Started gives the text of a command from the program that an agent starts for it, so that it can be looked at and shown: what comes after -c for a shell, and
// otherwise the program with its arguments. It isn't ok when the shell would read its commands from its input, where nobody sees them.
func Started(argv []string) (text string, ok bool) {
	if len(argv) == 0 {
		return "", false
	}
	if name := program(path.Base(argv[0])); slices.Contains(shells, name) {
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

// Written is a program with its arguments, as somebody would type it.
func Written(argv []string) (string, bool) {
	words := make([]string, len(argv))
	for i, a := range argv {
		if i == 0 {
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

// plain are values of settings of git that can't name a program.
var plain = regexp.MustCompile(`^[A-Za-z0-9.]+=(true|false|input|auto|[0-9]+)$`)

// looks are commands of git that only look at what is there, besides those of git.
var looks = []string{"symbolic-ref", "diff-files", "diff-index", "diff-tree", "cat-file", "check-ignore", "check-attr", "var"}

// Git is about git as a program starts it, without a shell. It gives the folder with the repository when that is named, and whether git only reads there. It isn't ok
// for any other program, and when an option in front could make git start one.
func Git(argv []string) (folder string, reads, ok bool) {
	if len(argv) == 0 || path.Base(argv[0]) != "git" {
		return "", false, false
	}
	args := argv[1:]
	for len(args) > 0 && strings.HasPrefix(args[0], "-") {
		name, value, joined := strings.Cut(args[0], "=")
		used := 1
		switch name {
		case "--no-pager", "-P", "--no-optional-locks", "--version":
			if joined {
				return "", false, false
			}
		case "--git-dir", "--work-tree", "-C", "-c":
			if !joined {
				if len(args) < 2 {
					return "", false, false
				}
				value, used = args[1], 2
			}
			switch name {
			case "--git-dir":
				folder = value
			case "-C", "-c":
				if joined || name == "-c" && !plain.MatchString(value) {
					return "", false, false
				}
			}
		default:
			return "", false, false
		}
		args = args[used:]
	}
	if len(args) == 0 {
		return folder, true, true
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
	return folder, reads, true
}
