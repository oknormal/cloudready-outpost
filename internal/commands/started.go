package commands

import (
	"path"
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
