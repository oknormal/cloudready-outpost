package commands

import (
	"encoding/base64"
	"encoding/binary"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf16"
)

// LookPowerShell says what is in a command of PowerShell.
func LookPowerShell(command string) Found { return shown(powershell(command, 0), command) }

// What cmd.exe reads over: "@" in front of a command, "^" in a word, and these signs between words.
var (
	silent = regexp.MustCompile(`(^|[&|(\n])[\s@;,=(]+`)
	apart  = strings.NewReplacer("^", "", ";", " ", ",", " ", "=", " ")
	// in front of a command there
	whether = regexp.MustCompile(`(?i)(^|[&|(\n])[\s@]*if\s+(?:/i\s+)?(?:not\s+)?(?:exist\s+\S+|defined\s+\S+|errorlevel\s+\d+|\S+?\s*(?:==|\sequ\s|\sneq\s|\slss\s|\sleq\s|\sgtr\s|\sgeq\s)\s*\S+)`)
	each    = regexp.MustCompile(`(?i)\bfor\s[^()\n]*\([^()\n]*\)\s*do\b`)
)

// LookEither is for a command that can be of bash, of PowerShell or of cmd.exe. It finds what any of them would.
func LookEither(command string) Found {
	f := Look(command)
	f.and(atPrompt(command, 0))
	return shown(f, command)
}

// atPrompt is what a text does in cmd.exe, which is close to PowerShell. What is behind "if" and "for" is a command there too.
func atPrompt(text string, depth int) Found {
	f := powershell(text, depth)
	f.and(look(apart.Replace(silent.ReplaceAllString(whether.ReplaceAllString(each.ReplaceAllString(text, "&"), "$1"), "$1 ")), depth))
	return f
}

// word is one of a command, without its quotes.
type word struct {
	text   string
	quoted bool // All or a part of it was in quotes
	bare   bool // and a part of it wasn't
	filled bool // There is a variable in its quotes
	calls  bool // "(" is right behind it, as in "$x.Delete("
	loose  bool // It can turn out to be git, as in "&(Get-Command git)"
}

// line is one command of a text.
type line struct {
	words  []word
	called bool // It starts with "&" or ".", so the first word is a program, whatever it looks like
	table  bool // It is in "@{ … }", where a name can have a value
}

// script is a text of PowerShell, taken apart.
type script struct {
	lines  []line
	inner  []string // Commands in "$( … )" in a string
	writes bool     // A redirect changes a file
	broken bool     // Something in it has no end

	now      line
	word     strings.Builder
	has      bool   // There is a word, which can be empty
	is       word   // What is known of it so far
	redirect bool   // The next word is where a redirect leads
	braces   []bool // Those that are open, and whether each is a table
}

func (s *script) add(r ...rune) {
	s.word.WriteString(string(r))
	s.has, s.is.bare = true, true
}

// put is add in quotes.
func (s *script) put(r ...rune) {
	s.word.WriteString(string(r))
	s.has, s.is.quoted = true, true
}

func (s *script) endWord() {
	if !s.has {
		return
	}
	w := s.is
	w.text = s.word.String()
	s.word.Reset()
	s.has, s.is = false, word{}
	switch {
	case s.redirect:
		s.redirect = false
		to := strings.ToLower(w.text)
		s.writes = s.writes || to != "$null" && to != "nul" && to != "/dev/null"
	case w.text == "--%" && !w.quoted: // Only says how to read the rest
	default:
		s.now.words = append(s.now.words, w)
	}
}

func (s *script) endLine() {
	s.endWord()
	if len(s.now.words) > 0 {
		s.now.table = len(s.braces) > 0 && s.braces[len(s.braces)-1]
		s.lines = append(s.lines, s.now)
		s.now = line{}
	}
}

// PowerShell takes these as quotes and dashes too.
var alike = strings.NewReplacer("‘", "'", "’", "'", "‚", "'", "‛", "'", "“", `"`, "”", `"`, "„", `"`, "–", "-", "—", "-", "―", "-", "\r\n", "\n", "\r", "\n", "\u0085", "\n", "\u2028", "\n",
	"\u2029", "\n")

func parse(text string) *script {
	s := &script{}
	t := []rune(alike.Replace(text))
	at := func(i int) rune {
		if i < len(t) {
			return t[i]
		}
		return 0
	}
	for i := 0; i < len(t); i++ {
		c := t[i]
		switch {
		case c == '`':
			i++
			switch next := at(i); next {
			case '\n':
				s.endWord()
			case 0:
			case 'n':
				// A new line in a word. In a word without quotes, the letter is what counts, as in "pu`sh"
				s.add(next)
			default:
				s.add(next)
			}
		case c == '(' && !s.has && s.now.called && len(s.now.words) == 0: // what it starts is in brackets, as in "&('git') push"
			end := min(closing(t, i), len(t))
			inner := string(t[i+1 : end])
			s.inner = append(s.inner, inner)
			w := word{text: unknown, bare: true, loose: strings.Contains(strings.ToLower(inner), "git")}
			if len(inner) < longestPart {
				if one := parse(inner).lines; len(one) == 1 && len(one[0].words) == 1 && one[0].words[0].value() {
					w = one[0].words[0]
				}
			}
			s.now.words = append(s.now.words, w)
			i = end
		case c == '(':
			if len(s.now.words) == 0 && !s.is.quoted && s.word.String() == "$" {
				s.word.Reset()
				s.has = false
				s.endLine()
				continue
			}
			if len(s.now.words) > 0 && !slices.Contains(keywords, strings.ToLower(s.now.words[0].text)) {
				if s.has && !s.is.quoted && (s.word.String() == "$" || s.word.String() == "@") {
					s.word.Reset()
					s.has = false
				}
				s.is.calls = s.has
				s.endWord()
				s.now.words = append(s.now.words, word{text: unknown, bare: true})
				s.endLine()
				continue
			}
			s.is.calls = s.has
			s.endLine()
		case c == '}':
			s.endLine()
			if len(s.braces) > 0 {
				s.braces = s.braces[:len(s.braces)-1]
			}
		case c == '{':
			table := strings.HasSuffix(s.word.String(), "@")
			s.endLine()
			s.braces = append(s.braces, table)
		case c == '\n' || c == ';' || c == '|' || c == ')':
			s.endLine()
		case c == '&':
			if at(i+1) == '&' {
				i++
				s.endLine()
				continue
			}
			s.endLine()
			s.now.called = true
		case c == '.' && !s.has && len(s.now.words) == 0 && (at(i+1) == ' ' || at(i+1) == '"' || at(i+1) == '\''):
			s.now.called = true
		case c == ',' || unicode.IsSpace(c):
			s.endWord()
		case c == '#' && !s.has:
			for i+1 < len(t) && t[i+1] != '\n' {
				i++
			}
		case c == '<' && at(i+1) == '#':
			end := strings.Index(string(t[i:]), "#>")
			if end < 0 {
				s.broken = true
				i = len(t)
				continue
			}
			i += len([]rune(string(t[i:])[:end])) + 1
		case c == '>':
			// What is before it can be the number of a stream, as in "2>"
			if before := s.word.String(); s.has && !s.is.quoted && (before == "*" || len(before) == 1 && before >= "1" && before <= "6") {
				s.word.Reset()
				s.has = false
			}
			s.endWord()
			if at(i+1) == '>' {
				i++
			}
			if at(i+1) == '&' && unicode.IsDigit(at(i+2)) { // Such as "2>&1", which writes no file
				i += 2
				continue
			}
			s.redirect = true
		case c == '$' && at(i+1) == '{': // A name in braces, such as ${env:ProgramFiles(x86)}
			for ; i < len(t) && t[i] != '}'; i++ {
				s.add(t[i])
			}
			s.add('}')
		case c == '=' && s.has && !s.is.quoted && strings.HasPrefix(s.word.String(), "$"):
			name := strings.TrimRight(s.word.String(), "+-*/%?")
			s.word.Reset()
			s.add([]rune(name)...)
			s.endWord()
			s.add('=')
			s.endWord()
		case (c == '+' || c == '-' || c == '*' || c == '/') && at(i+1) == '=' && !s.has:
			s.add('=')
			s.endWord()
			i++
		case c == '@' && (at(i+1) == '\'' || at(i+1) == '"'):
			i = s.here(t, i+1)
		case c == '\'' || c == '"':
			i = s.quote(t, i)
		default:
			s.add(c)
		}
	}
	s.endLine()
	return s
}

// quote reads a string that begins at i, and gives where it ends.
func (s *script) quote(t []rune, i int) int {
	mark := t[i]
	s.put()
	for i++; i < len(t); i++ {
		c := t[i]
		switch {
		case c == mark && i+1 < len(t) && t[i+1] == mark: // Twice is once
			s.put(mark)
			i++
		case c == mark:
			return i
		case mark == '"' && c == '`' && i+1 < len(t):
			i++
			s.put(t[i])
		case mark == '"' && c == '$' && i+1 < len(t) && t[i+1] == '(':
			end := closing(t, i+1)
			s.inner = append(s.inner, string(t[i+2:end]))
			s.is.filled = true
			if w := s.word.String(); w == "" || strings.HasPrefix(w, "-") && !strings.Contains(w, "=") {
				s.put([]rune(unknown)...)
			} else {
				s.put([]rune(named)...)
			}
			i = end
		default:
			s.is.filled = s.is.filled || mark == '"' && c == '$'
			s.put(c)
		}
	}
	s.broken = true
	return i
}

// closing finds the parenthesis that ends the one at i.
func closing(t []rune, i int) int {
	deep, mark := 0, rune(0)
	for ; i < len(t); i++ {
		switch c := t[i]; {
		case mark != 0:
			if c == mark {
				mark = 0
			}
		case c == '\'' || c == '"':
			mark = c
		case c == '`':
			i++
		case c == '(':
			deep++
		case c == ')':
			if deep--; deep == 0 {
				return i
			}
		}
	}
	return len(t)
}

// here reads a string over several lines, such as @' … '@, whose quote is at i.
func (s *script) here(t []rune, i int) int {
	mark := string(t[i])
	rest := string(t[i+1:])
	first, rest, ok := strings.Cut(rest, "\n")
	if !ok || strings.TrimSpace(first) != "" { // Not one after all
		return s.quote(t, i)
	}
	rest = "\n" + rest
	end := strings.Index(rest, "\n"+mark+"@")
	if end < 0 {
		s.broken = true
		return len(t)
	}
	body := []rune(strings.TrimPrefix(rest[:end], "\n"))
	s.put(body...)
	if mark == `"` {
		s.is.filled = slices.Contains(body, '$')
		for j := 0; j+1 < len(body); j++ {
			if body[j] == '$' && body[j+1] == '(' && (j == 0 || body[j-1] != '`') {
				e := closing(body, j+1)
				s.inner = append(s.inner, string(body[j+2:e]))
				j = e
			}
		}
	}
	return i + 1 + len([]rune(first)) + len([]rune(rest[:end])) + 2
}

// Words of the language in front of a command.
var keywords = []string{"if", "elseif", "else", "while", "do", "until", "try", "catch", "finally", "foreach", "return", "exit", "throw", "break", "continue"}

var (
	// A lone "$" or "@" is what is left in front of "(" or "{". What is in another drive than these can be a function, or a file.
	variable = regexp.MustCompile(`(?i)^!?([$@]|\$(\{((env|global|script|local|private|using):)?[^}:]*\}|((env|global|script|local|private|using):)?\w+|[?^$])(\.\w+)*)$`)
	amount   = regexp.MustCompile(`^-?\d+(\.\d+)?([kmg]b)?(\.\.(-?\d+|\$\w+))?$`)
	kind     = regexp.MustCompile(`^\[[\w.]+(\[[\w.\[\]]*\])?\]$`)
	operator = regexp.MustCompile(`(?i)^([-+*/%]|\.\.|-not|-(and|or|xor|band|bor|bxor|bnot|shl|shr|f|is|isnot|as|join)|-[ci]?(eq|ne|gt|ge|lt|le|(not)?(like|match|contains|in)|replace|split))$`)
	leading  = regexp.MustCompile(`(?i)^(!|-|-not|-bnot|-split|-join)$`)
	// A variable where one is set, and one in a word
	settable = regexp.MustCompile(`(?i)^\$(\{((global|script|local|private):)?[^}:]*\}|((global|script|local|private):)?\w+)$`)
	expands  = regexp.MustCompile(`\$(\{[^}]*\}|[\w:]*\w|[?^$])`)
	// Methods that run what they get
	invoking = regexp.MustCompile(`(?i)(\.(begin)?invoke\w*|::(create|start)|\.start)$`)
)

// value says that a word is only a value, and runs nothing.
func (w word) value() bool {
	if w.quoted {
		return !w.bare && !w.calls
	}
	return !w.calls && (variable.MatchString(w.text) || amount.MatchString(w.text) || kind.MatchString(w.text))
}

// calculates says that a line is a value by itself or an expression, such as "$x -eq 0".
func calculates(words []word) bool {
	return (words[0].value() || !words[0].quoted && leading.MatchString(words[0].text)) &&
		!slices.ContainsFunc(words[1:], func(w word) bool { return !w.value() && (w.quoted || !operator.MatchString(w.text)) })
}

// changing are words that change variables in another way.
var changing = regexp.MustCompile(`(?i)^(set-variable|sv|new-variable|nv|set|-ov|-outvariable|\[ref\].*|iex|invoke-expression)$`)

// constants are the variables of a text that have the same value wherever they are in it, and those that can hold git. Upper and lower case don't matter.
func (s *script) constants() (map[string]string, map[string]bool) {
	all, often, maybeGit := map[string]string{}, map[string]int{}, map[string]bool{}
	for _, l := range s.lines {
		for i, w := range l.words {
			if changing.MatchString(w.text) {
				return nil, maybeGit
			}
			if i+1 >= len(l.words) || w.quoted || !strings.HasPrefix(w.text, "$") || l.words[i+1].quoted || l.words[i+1].text != "=" && l.words[i+1].text != "in" {
				continue
			}
			name := nameOf(w.text)
			often[name]++
			for _, v := range l.words[i+2:] {
				if strings.Contains(strings.ToLower(v.text), "git") {
					maybeGit[name] = true
				}
			}
			if i+3 == len(l.words) && l.words[i+1].text == "=" {
				if v := l.words[i+2]; v.quoted && !v.bare && !v.filled && len(v.text) <= longestValue {
					all[name] = v.text
				}
			}
		}
	}
	for name, n := range often {
		if n > 1 {
			delete(all, name)
		}
	}
	return all, maybeGit
}

// nameOf is the name of a variable without what is around it.
func nameOf(variable string) string { return strings.ToLower(strings.Trim(variable, "${}")) }

// argument is what a program gets for a word, with the variables that are known.
func (w word) argument(known map[string]string) string {
	if w.quoted && !w.bare && !w.filled {
		return w.text
	}
	if !w.quoted && len(w.text) > 1 && w.text[0] == '@' { // all that is in a variable
		return unknown
	}
	return expands.ReplaceAllStringFunc(w.text, func(v string) string {
		if value, ok := known[nameOf(v)]; ok {
			return value
		}
		if w.quoted && !strings.HasPrefix(w.text, v) && (!strings.HasPrefix(w.text, "-") || strings.Contains(strings.SplitN(w.text, v, 2)[0], "=")) {
			return named
		}
		return unknown
	})
}

func powershell(text string, depth int) (f Found) {
	if depth > deepest {
		return Found{Other: true}
	}
	s := parse(text)
	if s.broken {
		f = roughly(text, depth)
	}
	f.Other = f.Other || s.writes
	for _, one := range s.inner {
		f.and(powershell(one, depth+1))
	}
	known, maybeGit := s.constants()
	for _, l := range s.lines {
		words := l.words
		for _, w := range words { // in a command too, what a method does isn't known
			if w.calls && strings.ContainsAny(w.text, "$:.") && w.text != "$" {
				f.Other = true
				f.hidden = f.hidden || invoking.MatchString(w.text)
			}
		}
		// A type can stand in front, such as "[string] $x"
		for len(words) > 1 && !l.called && !words[0].quoted && kind.MatchString(words[0].text) {
			words = words[1:]
		}
		// What only puts a value somewhere runs nothing. What comes after "=" can be a command. In a table, a name without "$" is put there.
		for len(words) > 1 && !l.called && words[1].text == "=" && !words[1].quoted && (l.table || strings.HasPrefix(words[0].text, "$")) {
			// Variables of the environment can make a program start another one, and those of other drives are functions and files
			f.Other = f.Other || strings.HasPrefix(words[0].text, "$") && !settable.MatchString(words[0].text)
			words = words[2:]
		}
		for !l.called && len(words) > 0 && !words[0].quoted && slices.Contains(keywords, strings.ToLower(words[0].text)) {
			words = words[1:]
		}
		if len(words) > 1 && !l.called && words[0].value() && strings.EqualFold(words[1].text, "in") { // of foreach
			words = words[2:]
		}
		if len(words) == 0 || !l.called && calculates(words) {
			continue
		}
		args := make([]string, len(words))
		for i, w := range words {
			args[i] = w.argument(known)
		}
		if at := words[0].text; strings.ContainsAny(at, `/\`) && ordinary(at) { // such as one in $env:ProgramFiles
			args[0] = at
		}
		called := call(args, depth)
		if l.called && (words[0].loose || maybeGit[nameOf(words[0].text)]) {
			called.loose = true
		}
		f.hidden = f.hidden || called.fed
		called.fed = false
		called.written(text)
		f.and(called)
	}
	if f.hidden {
		f.more(hints(text, f.loose))
	}
	return f
}

// values are the words that aren't options.
func values(args []string) (all []string) {
	for _, a := range args {
		if !strings.HasPrefix(a, "-") {
			all = append(all, a)
		}
	}
	return all
}

// commandPrompt is what cmd.exe gets. Git Bash writes "//c" for "/c".
func commandPrompt(args []string, depth int) (f Found) {
	args = slices.Clone(args)
	for i, a := range args {
		if !strings.HasPrefix(a, "/") {
			break
		}
		args[i] = "/" + strings.TrimLeft(a, "/")
	}
	text, _, ok := prompt(strings.Join(args, " "))
	if !ok {
		f.fed = true
		return f
	}
	return atPrompt(strings.ReplaceAll(text, "^", ""), depth)
}

// option says whether a is a short form of the option of PowerShell with that name.
func option(a, name string) bool {
	if len(a) < 2 || a[0] != '-' && a[0] != '/' {
		return false
	}
	return strings.HasPrefix(name, strings.ToLower(a[1:]))
}

// toPowerShell is what powershell.exe or pwsh get.
func toPowerShell(args []string, depth int) (f Found) {
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case option(a, "command") || option(a, "commandwithargs") || strings.EqualFold(a, "-cwa"):
			f.and(powershell(strings.Join(args[i+1:], " "), depth))
			f.fed = i+2 == len(args) && args[i+1] == "-"
			return f
		case option(a, "encodedcommand") || strings.EqualFold(a, "-ec"):
			if i+1 >= len(args) {
				return f
			}
			text, ok := decoded(args[i+1])
			if !ok {
				f.Other = true
				return f
			}
			f.and(powershell(text, depth))
			return f
		case option(a, "file"):
			f.goes(first(args[i+1:]))
			return f
		case valued(a):
			i++
		case strings.HasPrefix(a, "-"):
		default:
			// Without an option, pwsh takes it as a script, and Windows PowerShell as a command
			f.goes(a)
			f.and(powershell(strings.Join(args[i:], " "), depth))
			return f
		}
	}
	f.fed = true
	return f
}

// valued says whether an option of PowerShell has a value after it.
func valued(a string) bool {
	return option(a, "executionpolicy") || strings.EqualFold(a, "-ep") || option(a, "windowstyle") || option(a, "workingdirectory") || strings.EqualFold(a, "-wd") ||
		option(a, "inputformat") || option(a, "outputformat") || option(a, "version") || option(a, "configurationname") || option(a, "settingsfile")
}

// decoded is a command that PowerShell gets in base64.
func decoded(text string) (string, bool) {
	data, err := base64.StdEncoding.DecodeString(text)
	if err != nil || len(data)%2 != 0 {
		return "", false
	}
	units := make([]uint16, len(data)/2)
	for i := range units {
		units[i] = binary.LittleEndian.Uint16(data[2*i:])
	}
	return string(utf16.Decode(units)), true
}

// startedPowerShell is Started for one of PowerShell.
func startedPowerShell(argv []string) (text string, ok bool) {
	for i := 1; i < len(argv); i++ {
		a := argv[i]
		switch {
		case option(a, "noexit"): // it would go on with what comes from its input
			return "", false
		case option(a, "command"):
			text = strings.TrimSpace(strings.Join(argv[i+1:], " "))
			if text == "" || text == "-" {
				return "", false
			}
			return text, true
		case option(a, "encodedcommand") || strings.EqualFold(a, "-ec"):
			if i+1 != len(argv)-1 {
				return "", false
			}
			return decoded(argv[i+1])
		case option(a, "file"):
			if i+1 >= len(argv) || argv[i+1] == "-" {
				return "", false
			}
			return Written(argv)
		case valued(a):
			i++
		case a == "-":
			return "", false
		case !strings.HasPrefix(a, "-"):
			return Written(argv)
		}
	}
	return "", false
}

// Prompt takes the rest of a line apart that starts cmd.exe, and gives what that runs. It isn't ok when it would read commands from its input.
func Prompt(rest string) (text string, ok bool) {
	text, stays, ok := prompt(rest)
	if !ok || stays {
		return "", false
	}
	return text, strings.TrimSpace(text) != "" && !strings.ContainsAny(text, "\r\n")
}

// prompt is Prompt, which also says whether it stays there for more commands.
func prompt(rest string) (text string, stays, ok bool) {
	strips := false
	for {
		rest = strings.TrimLeft(rest, " \t")
		if len(rest) < 2 || rest[0] != '/' {
			return "", false, false
		}
		option := rest[1] | 0x20
		rest = rest[2:]
		if stays = option == 'k'; stays || option == 'c' || option == 'r' {
			break
		}
		strips = strips || option == 's'
		if end := strings.IndexAny(rest, " \t/"); end >= 0 { // some have a value, such as /v:on
			rest = rest[end:]
		} else {
			rest = ""
		}
	}
	text = strings.TrimSpace(rest)
	if strings.HasPrefix(text, `"`) {
		// Quotes around a program with a space in its name stay, and those around all of it go
		inner, after, closed := strings.Cut(text[1:], `"`)
		if strips || !closed || strings.Contains(after, `"`) || strings.ContainsAny(text, "&<>()@^|") || !strings.Contains(inner, " ") || !strings.ContainsAny(inner, `\/`) {
			text = text[1:]
			if last := strings.LastIndex(text, `"`); last >= 0 {
				text = text[:last] + text[last+1:]
			}
		}
	}
	return text, stays, true
}

// startProcess is what Start-Process, or "start" of cmd.exe, starts.
func startProcess(args []string, depth int) (f Found) {
	file, rest := "", []string{}
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case option(a, "filepath") && i+1 < len(args):
			i++
			file = args[i]
		case (option(a, "argumentlist") || strings.EqualFold(a, "-args")) && i+1 < len(args):
			i++
			rest = append(rest, args[i])
		case option(a, "workingdirectory") || option(a, "redirectstandardinput") || option(a, "redirectstandardoutput") || option(a, "redirectstandarderror") ||
			option(a, "verb") || option(a, "windowstyle") || option(a, "credential") || option(a, "environment"):
			i++
		case strings.HasPrefix(a, "-"):
			if len(rest) > 0 { // An argument of the program, after "-ArgumentList"
				rest = append(rest, a)
			}
		case strings.HasPrefix(a, "/") && len(a) == 2 && file == "": // An option of "start" in cmd.exe
		case a == "" && file == "": // The title of its window there
		default:
			if file == "" {
				file = a
			} else {
				rest = append(rest, a)
			}
		}
	}
	if file == "" {
		return f
	}
	// The arguments can be one string
	all := []string{file}
	for _, a := range rest {
		if a == unknown {
			all = append(all, a)
		} else {
			all = append(all, strings.Fields(strings.NewReplacer(`"`, "", "'", "").Replace(a))...)
		}
	}
	return call(all, depth)
}
