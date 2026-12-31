package settings

import (
	"errors"
	"fmt"
	"regexp"
	"runtime"
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

// Words splits a command that the person typed into a program and its arguments. No shell ever sees it, so what only a shell can do is refused, and not taken for a word.
func Words(line string) (words []string, err error) {
	line = strings.TrimSpace(line)
	if strings.ContainsAny(line, "\n\r") {
		return nil, errors.New("the command has to be one line")
	}
	word, has, quote := strings.Builder{}, false, rune(0)
	runes := []rune(line)
	for i := 0; i < len(runes); i++ {
		r, next := runes[i], rune(0)
		if i+1 < len(runes) {
			next = runes[i+1]
		}
		switch {
		case quote != 0 && r == quote:
			quote = 0
		case quote == '\'':
			word.WriteRune(r)
		case r == '\\' && next != 0 && (strings.ContainsRune(`"\$`+"`", next) || quote == 0 && strings.ContainsRune(` '|&;<>()`, next)): // any other one is part of a path on Windows
			word.WriteRune(next)
			i, has = i+1, true
		case r == '$' || r == '`' || quote == 0 && strings.ContainsRune("|&;<>()", r):
			return nil, fmt.Errorf("the command has a %c in it, which only works in a shell. Put it in quotes ('%c'), or name the program and its arguments alone", r, r)
		case quote != 0:
			word.WriteRune(r)
		case r == '\'' || r == '"':
			quote, has = r, true
		case r == ' ' || r == '\t':
			if has {
				words = append(words, word.String())
			}
			word, has = strings.Builder{}, false
		case r == '~' && !has && (next == 0 || strings.ContainsRune(` /\`, next)):
			word.WriteString(Typed("", "~"))
			has = true
		default:
			word.WriteRune(r)
			has = true
		}
	}
	if quote != 0 {
		return nil, fmt.Errorf("a %c is missing at the end of the command", quote)
	}
	if has {
		words = append(words, word.String())
	}
	if len(words) == 0 {
		return nil, errors.New("the command is missing")
	}
	if name, _, ok := strings.Cut(words[0], "="); ok && syntax.ValidName(name) {
		return nil, fmt.Errorf("the command starts with the variable %s, which only works in a shell. Name the program alone", name)
	}
	return words, nil
}

// path is one of Windows that Words reads as it is.
var path = regexp.MustCompile(`^[A-Za-z0-9_./:=@,+-]+(\\[A-Za-z0-9_./:=@,+-]+)+$`)

// Line writes a command so that nobody can take two words for one, and nothing in it is invisible. Words reads it again.
func Line(words []string) string {
	said := make([]string, len(words))
	for i, word := range words {
		if runtime.GOOS == "windows" && path.MatchString(word) {
			said[i] = word
			continue
		}
		quoted, err := syntax.Quote(word, syntax.LangBash)
		if err != nil { // it has a zero byte in it, which no command can have
			quoted = fmt.Sprintf("%q", word)
		}
		said[i] = quoted
	}
	return strings.Join(said, " ")
}
