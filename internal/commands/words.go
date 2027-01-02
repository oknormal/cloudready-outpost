package commands

import (
	"io"
	"path"
	"regexp"
	"slices"
	"strings"

	"mvdan.cc/sh/v3/expand"
	"mvdan.cc/sh/v3/syntax"
)

// What stands in a word for text that is only known when the command runs, such as "$x". For the parser of bash they are letters.
const (
	unknown = "\uE000" // any text: it can be an option, or several words. It is also in front of a word that begins with a wildcard.
	named   = "\uE001" // any text that is no option and no other word, such as the name of a branch, or what comes behind other text in quotes
)

// unsure says that a word can turn out to be an option or several words.
func unsure(a string) bool { return strings.Contains(a, unknown) }

// hazy says that a part of a word isn't known.
func hazy(a string) bool { return strings.ContainsAny(a, unknown+named) }

// longestValue is how much of a variable is followed.
const longestValue = 4096

// scope is what a text says by itself about its words: which variables have the same value wherever they are in it, and what its commands write.
type scope struct {
	known map[string]expand.Variable
	wrote map[*syntax.CmdSubst]string
}

func newScope(file *syntax.File) *scope {
	s := &scope{map[string]expand.Variable{}, map[*syntax.CmdSubst]string{}}
	times := map[string]int{}
	anything := false // another text runs here, and can set all of them
	var dynamicCmds []*syntax.Word
	markVar := func(name string) {
		if i := strings.IndexByte(name, '['); i >= 0 {
			name = name[:i]
		}
		if name != "" {
			times[name] += 2
		}
	}
	markWord := func(w *syntax.Word) {
		if name, ok := plainWord(w); ok {
			markVar(name)
		} else {
			anything = true
		}
	}
	markDecl := func(variant string, flags []string, words []*syntax.Word, assigns []*syntax.Assign) {
		if variant == "nameref" {
			anything = true
		}
		transform := false
		for _, fl := range flags {
			if strings.ContainsRune(fl, 'n') {
				anything = true
			}
			if strings.ContainsAny(fl, "iluc") {
				transform = true
			}
		}
		for _, a := range assigns {
			if a.Name != nil && transform {
				times[a.Name.Value] += 2
			}
		}
		for _, w := range words {
			val, ok := plainWord(w)
			if !ok {
				anything = true
			} else if lhs, _, hasEq := strings.Cut(val, "="); hasEq {
				markVar(strings.TrimSuffix(lhs, "+"))
			} else if transform {
				markVar(val)
			}
		}
	}
	markArithmLHS := func(x syntax.ArithmExpr) {
		if w, ok := x.(*syntax.Word); ok {
			markWord(w)
		} else {
			anything = true
		}
	}
	syntax.Walk(file, func(n syntax.Node) bool {
		switch n := n.(type) {
		case *syntax.Assign:
			if n.Name != nil && (!n.Naked || n.Value != nil) {
				times[n.Name.Value]++
				if n.Append || n.Index != nil {
					times[n.Name.Value]++
				}
			}
		case *syntax.WordIter:
			if n.Name != nil {
				times[n.Name.Value] += max(len(n.Items), 1)
			}
		case *syntax.ParamExp:
			if n.Exp != nil && (n.Exp.Op == syntax.AssignUnset || n.Exp.Op == syntax.AssignUnsetOrNull) {
				if n.Param != nil && !n.Excl && n.NestedParam == nil {
					times[n.Param.Value] += 2
				} else {
					anything = true
				}
			}
		case *syntax.BinaryArithm:
			if isArithmAssign(n.Op) {
				markArithmLHS(n.X)
			}
		case *syntax.UnaryArithm:
			if n.Op == syntax.Inc || n.Op == syntax.Dec {
				markArithmLHS(n.X)
			}
		case *syntax.FuncDecl:
			anything = true
		case *syntax.LetClause:
			for _, expr := range n.Exprs {
				if w, ok := expr.(*syntax.Word); ok {
					if val, ok := plainWord(w); !ok || strings.ContainsAny(val, "=,") || strings.Contains(val, "++") || strings.Contains(val, "--") {
						anything = true
					}
				}
			}
		case *syntax.DeclClause:
			var flags []string
			var words []*syntax.Word
			ended := false
			for _, a := range n.Args {
				if a.Name != nil {
					ended = true
					continue
				}
				if a.Value == nil {
					continue
				}
				if !ended {
					if val, ok := plainWord(a.Value); ok {
						if val == "--" {
							ended = true
							continue
						}
						if strings.HasPrefix(val, "-") && val != "-" {
							flags = append(flags, val[1:])
							continue
						}
						ended = true
					}
				}
				words = append(words, a.Value)
			}
			variant := ""
			if n.Variant != nil {
				variant = n.Variant.Value
			}
			markDecl(variant, flags, words, n.Args)
		case *syntax.CallExpr:
			i := 0
			for i < len(n.Args) {
				cmd, ok := plainWord(n.Args[i])
				if !ok {
					break
				}
				if cmd == "builtin" {
					i++
					if i < len(n.Args) {
						if w, ok := plainWord(n.Args[i]); ok {
							if w == "--" {
								i++
							} else if strings.HasPrefix(w, "-") && w != "-" {
								anything = true
								return true
							}
						}
					}
					continue
				}
				if cmd == "command" {
					j := i + 1
					for j < len(n.Args) {
						w, ok := plainWord(n.Args[j])
						if !ok || !strings.HasPrefix(w, "-") || w == "-" {
							break
						}
						if w == "--" {
							j++
							break
						}
						if strings.ContainsAny(w[1:], "vV") {
							return true
						}
						if strings.Trim(w[1:], "p") != "" {
							anything = true
							return true
						}
						j++
					}
					i = j
					continue
				}
				break
			}
			if i >= len(n.Args) {
				return true
			}
			cmd, ok := plainWord(n.Args[i])
			if !ok {
				dynamicCmds = append(dynamicCmds, n.Args[i])
				return true
			}
			rest := n.Args[i+1:]
			switch cmd {
			case "eval", "source", ".", "let", "trap", "alias", "unalias", "enable", "shopt", "bind", "complete", "compgen", "fc", "builtin", "command":
				anything = true
			case "declare", "typeset", "local", "export", "readonly", "nameref":
				var flags []string
				var words []*syntax.Word
				ended := false
				for _, w := range rest {
					if !ended {
						if val, ok := plainWord(w); ok {
							if val == "--" {
								ended = true
								continue
							}
							if strings.HasPrefix(val, "-") && val != "-" {
								flags = append(flags, val[1:])
								continue
							}
							ended = true
						}
					}
					words = append(words, w)
				}
				markDecl(cmd, flags, words, nil)
			case "read":
				wrote, ended := false, false
				for j := 0; j < len(rest); j++ {
					if !ended {
						val, ok := plainWord(rest[j])
						if !ok {
							anything = true
							wrote = true
							continue
						}
						if val == "--" {
							ended = true
							continue
						}
						if strings.HasPrefix(val, "-") && val != "-" {
							for k := 1; k < len(val); k++ {
								switch val[k] {
								case 'a':
									if k+1 < len(val) {
										markVar(val[k+1:])
									} else if j+1 < len(rest) {
										j++
										markWord(rest[j])
									}
									wrote = true
									k = len(val)
								case 'd', 'i', 'n', 'N', 'p', 't', 'u':
									if k+1 == len(val) && j+1 < len(rest) {
										j++
									}
									k = len(val)
								}
							}
							continue
						}
						ended = true
					}
					markWord(rest[j])
					wrote = true
				}
				if !wrote {
					times["REPLY"] += 2
				}
			case "mapfile", "readarray":
				wrote, ended := false, false
				for j := 0; j < len(rest); j++ {
					if !ended {
						val, ok := plainWord(rest[j])
						if !ok {
							anything = true
							wrote = true
							continue
						}
						if val == "--" {
							ended = true
							continue
						}
						if strings.HasPrefix(val, "-") && val != "-" {
							for k := 1; k < len(val); k++ {
								if strings.ContainsRune("dnOsucC", rune(val[k])) {
									if k+1 == len(val) && j+1 < len(rest) {
										j++
									}
									break
								}
							}
							continue
						}
						ended = true
					}
					markWord(rest[j])
					wrote = true
				}
				if !wrote {
					times["MAPFILE"] += 2
				}
			case "printf":
				for j := 0; j < len(rest); j++ {
					val, ok := plainWord(rest[j])
					if !ok {
						anything = true
						break
					}
					if val == "--" || !strings.HasPrefix(val, "-") || val == "-" {
						break
					}
					if val == "-v" {
						if j+1 < len(rest) {
							j++
							markWord(rest[j])
						} else {
							anything = true
						}
					} else if strings.HasPrefix(val, "-v") {
						markVar(val[2:])
					}
				}
			case "getopts":
				times["OPTARG"] += 2
				times["OPTIND"] += 2
				var pos []*syntax.Word
				ended := false
				for _, w := range rest {
					if !ended {
						if val, ok := plainWord(w); ok && val == "--" {
							ended = true
							continue
						}
						ended = true
					}
					pos = append(pos, w)
				}
				if len(pos) >= 2 {
					markWord(pos[1])
				} else {
					anything = true
				}
			case "unset":
				ended := false
				for _, w := range rest {
					if !ended {
						if val, ok := plainWord(w); ok {
							if val == "--" {
								ended = true
								continue
							}
							if strings.HasPrefix(val, "-") && val != "-" {
								continue
							}
							ended = true
						}
					}
					markWord(w)
				}
			}
		}
		return true
	})
	if anything {
		return s
	}
	keep := func(name string, v expand.Variable) {
		if times[name] == 1 && len(v.Str) < longestValue && len(strings.Join(v.List, " ")) < longestValue {
			v.Set = true
			s.known[name] = v
		}
	}
	syntax.Walk(file, func(n syntax.Node) bool {
		switch n := n.(type) {
		case *syntax.Assign:
			switch {
			case n.Name == nil || n.Naked && n.Value == nil:
			case n.Array != nil:
				var items []*syntax.Word
				for _, e := range n.Array.Elems {
					if e.Index != nil || e.Value == nil {
						return true
					}
					items = append(items, e.Value)
				}
				keep(n.Name.Value, expand.Variable{Kind: expand.Indexed, List: s.words(items)})
			default:
				keep(n.Name.Value, expand.Variable{Kind: expand.String, Str: s.text(n.Value, expand.AssignValue)})
			}
		case *syntax.WordIter:
			if n.Name != nil && len(n.Items) == 1 {
				if all := s.words(n.Items); len(all) == 1 && !hazy(all[0]) {
					keep(n.Name.Value, expand.Variable{Kind: expand.String, Str: all[0]})
				}
			}
		}
		return true
	})
	if times["IFS"] > 0 {
		clear(s.known)
		return s
	}
	for _, w := range dynamicCmds {
		name, ok := simpleParam(w)
		if !ok {
			clear(s.known)
			break
		}
		v, ok := s.known[name]
		if !ok || !v.Set || v.Kind != expand.String || hazy(v.Str) || !safeDynamicCmd(v.Str) {
			clear(s.known)
			break
		}
	}
	return s
}

func simpleParam(w *syntax.Word) (string, bool) {
	if w == nil || len(w.Parts) != 1 {
		return "", false
	}
	part := w.Parts[0]
	if dq, ok := part.(*syntax.DblQuoted); ok {
		if len(dq.Parts) != 1 {
			return "", false
		}
		part = dq.Parts[0]
	}
	p, ok := part.(*syntax.ParamExp)
	if !ok || p.Param == nil || p.Excl || p.NestedParam != nil || p.Flags != nil || p.Exp != nil ||
		p.Index != nil || p.Slice != nil || p.Repl != nil || p.Names != 0 || p.Length || p.Width || p.IsSet {
		return "", false
	}
	return p.Param.Value, true
}

func safeDynamicCmd(val string) bool {
	if strings.ContainsAny(val, ";|&()<>`$\"'*?![]{}~=\n\r\t") {
		return false
	}
	fields := strings.Fields(val)
	if len(fields) == 0 || strings.HasPrefix(fields[0], "-") {
		return false
	}
	switch path.Base(fields[0]) {
	case "eval", "source", ".", "let", "read", "mapfile", "readarray", "printf", "getopts", "unset",
		"declare", "typeset", "local", "export", "readonly", "nameref", "trap", "alias", "unalias",
		"enable", "shopt", "bind", "complete", "compgen", "fc", "builtin", "command", "exec", "set":
		return false
	}
	return true
}

// places are variables with a folder.
var places = []string{"HOME", "PWD", "OLDPWD", "TMPDIR"}

// plainWord returns the unquoted text of w when no expansion can happen in it.
func plainWord(w *syntax.Word) (string, bool) {
	if w == nil {
		return "", false
	}
	var b strings.Builder
	for _, part := range w.Parts {
		switch p := part.(type) {
		case *syntax.Lit:
			unescapeLit(&b, p.Value, false)
		case *syntax.SglQuoted:
			if p.Dollar {
				return "", false
			}
			b.WriteString(p.Value)
		case *syntax.DblQuoted:
			for _, inner := range p.Parts {
				l, ok := inner.(*syntax.Lit)
				if !ok {
					return "", false
				}
				unescapeLit(&b, l.Value, true)
			}
		default:
			return "", false
		}
	}
	return b.String(), true
}

func unescapeLit(b *strings.Builder, s string, quoted bool) {
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' || i+1 >= len(s) {
			b.WriteByte(s[i])
			continue
		}
		next := s[i+1]
		if next == '\n' {
			i++
			continue
		}
		if !quoted || strings.ContainsRune("$`\"\\", rune(next)) {
			b.WriteByte(next)
			i++
			continue
		}
		b.WriteByte(s[i])
	}
}

func isArithmAssign(op syntax.BinAritOperator) bool {
	switch op {
	case syntax.Assgn, syntax.AddAssgn, syntax.SubAssgn, syntax.MulAssgn, syntax.QuoAssgn, syntax.RemAssgn,
		syntax.AndAssgn, syntax.OrAssgn, syntax.XorAssgn, syntax.ShlAssgn, syntax.ShrAssgn,
		syntax.AndBoolAssgn, syntax.OrBoolAssgn, syntax.XorBoolAssgn, syntax.PowAssgn:
		return true
	}
	return false
}

// Get is for expand, which asks for each variable here.
func (s *scope) Get(name string) expand.Variable {
	value := unknown
	if v, ok := s.known[name]; ok {
		return v
	}
	switch {
	case name == "IFS":
		return expand.Variable{}
	case slices.Contains(places, name), strings.HasPrefix(name, "HOME "):
		value = "/" + named
	case len(name) == 1 && strings.Contains("?#$!", name):
		value = named
	}
	return expand.Variable{Set: true, Kind: expand.String, Str: value}
}

// Each is for expand too, which needs none of them.
func (s *scope) Each(func(string, expand.Variable) bool) {}

func (s *scope) config() *expand.Config {
	return &expand.Config{Env: s, CmdSubst: func(w io.Writer, c *syntax.CmdSubst) error {
		_, err := io.WriteString(w, s.writes(c))
		return err
	}}
}

// writes is what a command in "$(…)" gives.
func (s *scope) writes(c *syntax.CmdSubst) string {
	text, done := s.wrote[c]
	if !done {
		s.wrote[c] = unknown // it can't be in itself, so this is only for the time until it is there
		text, done = s.says(c.Stmts)
		if text = strings.TrimRight(text, "\n"); !done || len(text) > longestValue {
			text = unknown
		}
		s.wrote[c] = text
	}
	return text
}

// words are those of a command, in the way that it gets them, without the names of files for wildcards.
func (s *scope) words(all []*syntax.Word) (args []string) {
	for _, w := range all {
		fields, err := expand.Fields(s.config(), &syntax.Word{Parts: s.plain(w.Parts, false, false)})
		if err != nil {
			args = append(args, unknown)
			continue
		}
		if matching(w) && len(fields) > 0 {
			fields[0] = unknown + fields[0]
		}
		args = append(args, fields...)
	}
	return args
}

// text is a word as the value of a variable, or with expand.Document what is in a here-document.
func (s *scope) text(w *syntax.Word, as func(*expand.Config, *syntax.Word) (string, error)) string {
	if w == nil {
		return ""
	}
	text, err := as(s.config(), &syntax.Word{Parts: s.plain(w.Parts, true, false)})
	if err != nil {
		return unknown
	}
	return text
}

// plain puts unknown or named in place of each part that can't be worked out here. In quotes and behind other text, it can't become an option any more.
func (s *scope) plain(parts []syntax.WordPart, whole, quoted bool) (all []syntax.WordPart) {
	begun := false
	for _, part := range parts {
		lit, is := part.(*syntax.Lit)
		whole = whole || is && strings.Contains(lit.Value, "{") && !quoted // which can make several words
	}
	for _, part := range parts {
		stands := unknown
		if begun && quoted && !whole {
			stands = named
		}
		switch p := part.(type) {
		case *syntax.Lit:
			begun = begun || p.Value != ""
		case *syntax.SglQuoted:
			begun = begun || p.Value != ""
		case *syntax.DblQuoted:
			inner := s.plain(p.Parts, whole, true)
			if begun && !whole {
				for i, one := range inner {
					if l, is := one.(*syntax.Lit); is && l.Value == unknown {
						inner[i] = &syntax.Lit{Value: named}
					}
				}
			}
			for _, one := range inner {
				l, is := one.(*syntax.Lit)
				begun = begun || is && l.Value != "" && l.Value != unknown
			}
			part = &syntax.DblQuoted{Dollar: p.Dollar, Parts: inner}
		case *syntax.ParamExp:
			if !s.follows(p) {
				part = &syntax.Lit{Value: stands}
			} else if !quoted && !whole && p.Param != nil && strings.Contains(s.Get(p.Param.Value).Str, "/"+named) {
				part = &syntax.Lit{Value: unknown}
			}
		case *syntax.CmdSubst:
			if text := s.writes(p); text == unknown {
				part = &syntax.Lit{Value: stands}
			} else if !quoted && !whole && strings.Contains(text, "/"+named) {
				part = &syntax.Lit{Value: unknown}
			}
		case *syntax.ArithmExp:
			part = &syntax.Lit{Value: named}
		case *syntax.ProcSubst:
			part = &syntax.Lit{Value: "/dev/fd/" + named}
		}
		all = append(all, part)
	}
	return all
}

// follows says that the value of "$x" or "${x…}" comes from what is known here.
func (s *scope) follows(p *syntax.ParamExp) bool {
	if p.Param == nil || p.Excl || p.NestedParam != nil || p.Flags != nil {
		return false
	}
	if _, ok := s.known[p.Param.Value]; ok {
		return true
	}
	if p.Exp != nil && p.Index == nil { // what is used when there is a value
		return p.Exp.Op == syntax.AlternateUnset || p.Exp.Op == syntax.AlternateUnsetOrNull
	}
	return p.Exp == nil && p.Index == nil && p.Slice == nil && p.Repl == nil && p.Names == 0 && !p.Length && !p.Width && !p.IsSet && s.Get(p.Param.Value).Str != unknown
}

// matching says that the names of files come in place of a word, and the first can begin with anything: in a folder with a file "-Osh", "git grep -e x *" runs sh.
func matching(w *syntax.Word) bool {
	for _, part := range w.Parts {
		switch part := part.(type) {
		case *syntax.Lit:
			return part.Value != "" && (part.Value[0] == '*' || part.Value[0] == '?' || part.Value[0] == '[' && strings.Contains(part.Value, "]"))
		case *syntax.SglQuoted:
			if part.Value != "" {
				return false
			}
		case *syntax.DblQuoted:
			if len(part.Parts) > 0 {
				return false
			}
		default:
			return false
		}
	}
	return false
}

// short are programs of the system that write one line that doesn't begin with "-", however they are called.
var short = []string{"uname", "nproc", "whoami", "hostname", "arch"}

// says is what commands write, when that is clear before they run.
func (s *scope) says(all []*syntax.Stmt) (text string, known bool) {
	var b strings.Builder
	for _, one := range all {
		part, ok := s.said(one)
		if !ok {
			return "", false
		}
		b.WriteString(part)
	}
	return b.String(), true
}

func (s *scope) said(one *syntax.Stmt) (text string, known bool) {
	given, has := "", false // its input
	for _, r := range one.Redirs {
		switch r.Op {
		case syntax.Hdoc, syntax.DashHdoc:
			given, has = s.text(r.Hdoc, expand.Document), true
		case syntax.WordHdoc:
			given, has = s.text(r.Word, expand.Literal)+"\n", true
		case syntax.RdrIn, syntax.DplIn:
			return "", false
		default:
			if r.N == nil || r.N.Value == "1" { // it goes elsewhere
				return "", true
			}
		}
	}
	switch c := one.Cmd.(type) {
	case *syntax.Block:
		return s.says(c.Stmts)
	case *syntax.Subshell:
		return s.says(c.Stmts)
	case *syntax.BinaryCmd:
		if c.Op == syntax.AndStmt || c.Op == syntax.OrStmt {
			return s.says([]*syntax.Stmt{c.X, c.Y})
		}
	case *syntax.CallExpr:
		if len(c.Args) == 0 {
			return "", true
		}
		args := s.words(c.Args)
		if len(args) == 0 {
			return "", false
		}
		rest := args[1:]
		switch {
		case args[0] == "cd" || args[0] == "true" || args[0] == "set" || args[0] == "export":
			return "", true
		case args[0] == "echo":
			escapes := false
			for len(rest) > 0 && echoes.MatchString(rest[0]) {
				for _, ch := range rest[0][1:] {
					if ch == 'e' || ch == 'E' {
						escapes = ch == 'e'
					}
				}
				rest = rest[1:]
			}
			text := strings.Join(rest, " ")
			if escapes && (strings.Contains(text, `\`) || hazy(text)) {
				return "", false
			}
			if len(rest) > 0 && hazy(rest[0]) && strings.Contains(text, `\`) {
				return "", false
			}
			return strings.ReplaceAll(text, `\n`, "\n") + "\n", true
		case args[0] == "printf":
			return printed(rest)
		case args[0] == "cat" && has && len(values(rest)) == 0:
			return given, true
		case args[0] == "which" && len(rest) == 1, args[0] == "command" && len(rest) == 2 && rest[0] == "-v", args[0] == "type" && len(rest) == 2 && strings.EqualFold(rest[0], "-p"):
			return rest[len(rest)-1], true
		case args[0] == "pwd", args[0] == "mktemp" && len(values(rest)) == 0:
			return "/" + named, true
		case slices.Contains(short, args[0]), args[0] == "date" && !slices.ContainsFunc(rest, func(a string) bool { return !dates.MatchString(a) }):
			return named, true
		case args[0] == "git" && oneName.MatchString(strings.Join(rest, " ")):
			return named, true
		case args[0] == "git" && onePath.MatchString(strings.Join(rest, " ")):
			return "/" + named, true
		}
	}
	return "", false
}

var (
	echoes = regexp.MustCompile(`^-[neE]+$`)
	dates  = regexp.MustCompile(`^(-u|\+[%\w].*)$`)
	// What makes git write one name or one hash
	oneName = regexp.MustCompile(`^(branch --show-current|merge-base( [\w/.][\w/.~^@{}-]*){2}|rev-parse( (--abbrev-ref|--short(=\d+)?|--verify|-q|[\w/.][\w/.~^@{}-]*))+)$`)
	onePath = regexp.MustCompile(`^rev-parse( (--show-toplevel|--git-dir|--git-common-dir|-q))+$`)
)

// printed is what printf makes of its words. It gives up on flags, unknown escapes or format specifiers other than %% and %s.
func printed(args []string) (string, bool) {
	if len(args) > 0 && strings.HasPrefix(args[0], "-") && args[0] != "--" {
		return "", false
	}
	if len(args) > 0 && args[0] == "--" {
		args = args[1:]
	}
	if len(args) == 0 {
		return "", true
	}
	if hazy(args[0]) {
		return "", false
	}
	format, ok := unescaped(args[0])
	if !ok {
		return "", false
	}
	rest := args[1:]
	var b strings.Builder
	for {
		used := false
		for i := 0; i < len(format); i++ {
			if format[i] != '%' {
				b.WriteByte(format[i])
				continue
			}
			if i+1 >= len(format) {
				return "", false
			}
			switch format[i+1] {
			case '%':
				b.WriteByte('%')
			case 's':
				if len(rest) > 0 {
					b.WriteString(rest[0])
					rest, used = rest[1:], true
				}
			default:
				return "", false
			}
			i++
		}
		if len(rest) == 0 || !used || b.Len() > longestValue {
			return b.String(), true
		}
	}
}

// unescaped replaces the literal escapes printf accepts here and refuses the rest, so \\n stays literal instead of becoming a newline.
func unescaped(s string) (string, bool) {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' {
			b.WriteByte(s[i])
			continue
		}
		if i+1 >= len(s) {
			return "", false
		}
		switch s[i+1] {
		case 'n':
			b.WriteByte('\n')
		case 't':
			b.WriteByte('\t')
		case '"':
			b.WriteByte('"')
		case '\\':
			b.WriteByte('\\')
		default:
			return "", false
		}
		i++
	}
	return b.String(), true
}
