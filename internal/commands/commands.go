// Package commands recognises what a command of an agent is about, such as a commit or a deploy, so that the right permission counts for it. Look is
// for commands of bash, and LookPowerShell for those of PowerShell.
//
// It goes by the words of the command. A script with another name isn't recognised, and nothing here keeps anybody from anything: that is up to the
// sandbox. What it gets wrong is a question too many, or a deploy that wasn't seen.
package commands

import (
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"mvdan.cc/sh/v3/expand"
	"mvdan.cc/sh/v3/syntax"
)

// Found is all that a command does, as far as its words say.
type Found struct {
	// Push, PullRequest and Merge change what is on a remote. Outpost has tools for these.
	Push, PullRequest, Merge bool
	Deploy                   bool
	// Commit makes commits or branches. Work only changes which files and changes are at hand, such as "git add".
	Commit, Work bool
	// Files says that the files at hand change or go with it, such as with "git restore", and not only what the next commit has.
	Files bool
	// Read only looks at something, and starts no other program.
	Read bool
	// Other is everything else that runs.
	Other bool
	// Deploys and Commits are the parts of the command that make it a Deploy or a Commit, as they are written there, for the person to see. What isn't
	// written so, such as with "\" in a word, is left out.
	Deploys, Commits []string
	// Outposts is how each program that is called outpost is started, when that changes something in Outpost, such as its settings.
	Outposts []string
	// The words of those that aren't looked up in the text yet.
	deploys, commits [][]string
	// hidden says that something runs here that can't be read, such as "$x", and loose that it is a command of git. Then all that is written in the text counts.
	hidden, loose bool
	// fed says that it takes commands from its input.
	fed bool
}

// And is what is in either of them.
func (f Found) And(o Found) Found {
	f.and(o)
	return f
}

func (f *Found) and(o Found) {
	f.Push = f.Push || o.Push
	f.PullRequest = f.PullRequest || o.PullRequest
	f.Merge = f.Merge || o.Merge
	f.Deploy = f.Deploy || o.Deploy
	f.Commit = f.Commit || o.Commit
	f.Work = f.Work || o.Work
	f.Files = f.Files || o.Files
	f.Read = f.Read || o.Read
	f.Other = f.Other || o.Other
	f.Deploys, f.Commits = append(f.Deploys, o.Deploys...), append(f.Commits, o.Commits...)
	f.Outposts = append(f.Outposts, o.Outposts...)
	f.deploys, f.commits = append(f.deploys, o.deploys...), append(f.commits, o.commits...)
	f.hidden, f.loose, f.fed = f.hidden || o.hidden, f.loose || o.loose, f.fed || o.fed
}

// more is and, for what something else starts: that runs in any case, so only what has a permission of its own counts.
func (f *Found) more(o Found) {
	o.Work, o.Files, o.Read, o.Other = false, false, false, false
	f.and(o)
}

// longestPart is how long one of Deploys and Commits can be.
const longestPart = 100

// written finds the words that made it a Deploy or a Commit in the text that they are from.
func (f *Found) written(text string) {
	find := func(parts []string, all [][]string) []string {
		for _, words := range all {
			if part := piece(text, words); part != "" && !slices.Contains(parts, part) {
				parts = append(parts, part)
			}
		}
		return parts
	}
	f.Deploys, f.Commits = find(f.Deploys, f.deploys), find(f.Commits, f.commits)
	f.deploys, f.commits = nil, nil
}

// piece is the shortest part of the text from the first of the words to the last one, within one command and one line. Empty when there is none.
func piece(text string, words []string) string {
	first, last := certain(words[0]), certain(words[len(words)-1])
	for from := 0; first != "" && from < len(text); {
		i := strings.Index(text[from:], first)
		if i < 0 {
			break
		}
		i += from
		from = i + 1
		end := i + len(first)
		if len(words) > 1 {
			j := strings.Index(text[end:], last)
			if j < 0 {
				break
			}
			end += j + len(last)
		}
		part := text[i:end]
		if !strings.ContainsAny(part, "\r\n;|&") && strings.Count(part, `"`)%2 == 0 && strings.Count(part, "'")%2 == 0 && utf8.RuneCountInString(part) <= longestPart {
			return part
		}
	}
	return ""
}

// certain is the longest part of a word that is known.
func certain(word string) (part string) {
	for _, p := range strings.FieldsFunc(word, func(r rune) bool { return hazy(string(r)) }) {
		if p = strings.TrimLeft(p, "/"); len(p) > len(part) {
			part = p
		}
	}
	return part
}

// deepest is how many commands in commands are followed, as in sh -c "sh -c …".
const deepest = 8

// Look says what is in a command.
func Look(command string) Found { return shown(look(command, 0), command) }

// Called is Look for a program with its arguments.
func Called(argv []string) Found { return call(argv, 0) }

// shown keeps of Deploys and Commits what is in the command itself: a part of a command in a command can be written in another way.
func shown(f Found, command string) Found {
	elsewhere := func(part string) bool { return !strings.Contains(command, part) }
	f.Deploys, f.Commits = slices.DeleteFunc(f.Deploys, elsewhere), slices.DeleteFunc(f.Commits, elsewhere)
	slices.Sort(f.Deploys)
	slices.Sort(f.Commits)
	f.Deploys, f.Commits = slices.Compact(f.Deploys), slices.Compact(f.Commits)
	return f
}

func look(text string, depth int) (f Found) {
	if depth > deepest {
		return Found{Other: true}
	}
	text = strings.ReplaceAll(text, named, unknown) // in a command in a command, it isn't in quotes any more
	file, err := syntax.NewParser(syntax.Variant(syntax.LangBash)).Parse(strings.NewReader(text), "")
	if err != nil { // such as one for PowerShell
		return roughly(text, depth)
	}
	s := newScope(file)
	inputs := map[*syntax.CallExpr]input{}
	syntax.Walk(file, func(n syntax.Node) bool {
		switch n := n.(type) {
		case *syntax.Stmt:
			if slices.ContainsFunc(n.Redirs, func(r *syntax.Redirect) bool { return r.Hdoc != nil || r.Op == syntax.WordHdoc || r.Op == syntax.RdrIn }) {
				feed(n, input{redirects: n.Redirs}, inputs)
			}
		case *syntax.BinaryCmd:
			if n.Op == syntax.Pipe || n.Op == syntax.PipeAll {
				feed(n.Y, input{from: n.X}, inputs)
			}
		case *syntax.CallExpr:
			args := s.words(n.Args)
			if len(n.Assigns) > 0 { // variables can make a program start another one, also those that come after it
				f.Other = true
			}
			in, has := inputs[n]
			if has && len(args) > 0 && program(path.Base(args[0])) == "xargs" {
				if given, ok := s.given(in); ok {
					args = filled(args, given)
				} else if len(args) > 1 {
					args = append(args, unknown)
				}
			}
			called := call(args, depth)
			if called.fed && has {
				switch given, ok := s.given(in); {
				case ok:
					called.and(look(given, depth+1))
				case in.file() != nil:
					called.goes(strings.Join(s.words([]*syntax.Word{in.file()}), ""))
				default:
					called.hidden = true
				}
			}
			called.fed = false
			called.written(text[n.Pos().Offset():min(int(n.End().Offset()), len(text))])
			f.and(called)
		case *syntax.Redirect:
			f.Other = f.Other || writes(n)
		case *syntax.FuncDecl, *syntax.CoprocClause, *syntax.DeclClause:
			f.Other = true
		case *syntax.TestClause, *syntax.ArithmCmd, *syntax.ArithmExp, *syntax.LetClause, *syntax.CStyleLoop: // bash runs a command in the text of a number: a[$(…)]
			f.Other = true
		case *syntax.ExtGlob: // where zsh takes a command: *(e:…:)
			f.Other = true
		case *syntax.WordIter: // it sets a variable, and PATH leads to other programs
			f.Other = f.Other || n.Name == nil || !counter.MatchString(n.Name.Value) || strings.HasSuffix(n.Name.Value, "path")
		case *syntax.ParamExp:
			f.Other = f.Other || n.Excl || n.Index != nil || n.Slice != nil || n.Exp != nil && slices.Contains(setting, n.Exp.Op)
		}
		return true
	})
	if f.hidden {
		f.more(hints(text, f.loose))
	}
	return f
}

// input is where a command reads from: what comes through a pipe, or what redirects give it.
type input struct {
	from      *syntax.Stmt
	redirects []*syntax.Redirect
}

// feed says for each command in a statement what its input is.
func feed(one *syntax.Stmt, in input, all map[*syntax.CallExpr]input) {
	switch c := one.Cmd.(type) {
	case *syntax.CallExpr:
		all[c] = in // what is further inside comes later, and counts
	case *syntax.BinaryCmd:
		feed(c.X, in, all)
		if c.Op == syntax.AndStmt || c.Op == syntax.OrStmt {
			feed(c.Y, in, all)
		}
	case *syntax.Subshell:
		for _, s := range c.Stmts {
			feed(s, in, all)
		}
	case *syntax.Block:
		for _, s := range c.Stmts {
			feed(s, in, all)
		}
	}
}

// file is the one that an input is from.
func (in input) file() *syntax.Word {
	for _, r := range in.redirects {
		if r.Op == syntax.RdrIn {
			return r.Word
		}
	}
	return nil
}

// given is the text of an input, when that is clear before the command runs.
func (s *scope) given(in input) (text string, known bool) {
	if in.from != nil {
		return s.says([]*syntax.Stmt{in.from})
	}
	for _, r := range in.redirects {
		switch {
		case r.Hdoc != nil:
			text, known = s.text(r.Hdoc, expand.Document), true
		case r.Op == syntax.WordHdoc:
			text, known = s.text(r.Word, expand.Literal), true
		}
	}
	return text, known
}

// filled is the command of xargs with what that gets.
func filled(args []string, given string) []string {
	for i, a := range args {
		mark, start := "", 0
		switch {
		case a == "-I" && i+1 < len(args):
			mark, start = args[i+1], i+2
		case strings.HasPrefix(a, "-I") && len(a) > 2:
			mark, start = a[2:], i+1
		default:
			continue
		}
		all := slices.Clone(args[:start])
		text := strings.TrimSpace(given)
		for _, one := range args[start:] {
			if one == mark {
				all = append(all, strings.Fields(text)...)
			} else {
				all = append(all, strings.ReplaceAll(one, mark, text))
			}
		}
		return all
	}
	return append(slices.Clone(args), strings.Fields(given)...)
}

// counter is how the variable of a loop is called that no program goes by. "path" is PATH in zsh.
var counter = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

// setting are ends of ${x…} that set a variable or read its text again.
var setting = []syntax.ParExpOperator{syntax.OtherParamOps, syntax.AssignUnset, syntax.AssignUnsetOrNull}

// stream is what stands for an output that is open already, as in "2>&1".
var stream = regexp.MustCompile(`^(\d+-?|-)$`)

// writes says whether a redirect changes a file.
func writes(r *syntax.Redirect) bool {
	switch r.Op {
	case syntax.RdrIn, syntax.Hdoc, syntax.DashHdoc, syntax.WordHdoc, syntax.DplIn:
		return false
	case syntax.DplOut: // with anything else behind it, ">&" is for a file
		if r.Word != nil && stream.MatchString(r.Word.Lit()) {
			return false
		}
	}
	return r.Word == nil || r.Word.Lit() != "/dev/null"
}

var shells = []string{"sh", "bash", "zsh", "dash", "ksh", "fish"}

var reads = []string{"ls", "cat", "head", "tail", "wc", "pwd", "grep", "cd", "true", "echo", "test", "[", "which", "basename", "dirname"}

// glued is cmd.exe with its first option right behind it, as in "cmd/c".
var glued = regexp.MustCompile(`(?i)^cmd(\.exe)?/`)

var (
	assignment = regexp.MustCompile(`^\w+=`)
	duration   = regexp.MustCompile(`^\d+(\.\d+)?[smhd]?$`)
)

func call(args []string, depth int) (f Found) {
	if len(args) == 0 {
		return f
	}
	if depth > deepest {
		return Found{Other: true}
	}
	if glued.MatchString(args[0]) { // cmd.exe needs no space there
		args = append([]string{"cmd", args[0][strings.Index(args[0], "/"):]}, args[1:]...)
	}
	file := path.Base(strings.ReplaceAll(args[0], `\`, "/"))
	if hazy(file) {
		return Found{Other: true, hidden: true}
	}
	file = strings.TrimSuffix(file, ".exe")
	name := program(file)
	rest := args[1:]
	if started, ok := other(name, rest, depth+1); ok {
		f.Other = true
		f.more(started)
		return f
	}
	switch {
	case name == "cmd":
		f.Other = true
		f.and(commandPrompt(rest, depth+1))
	case name == "powershell" || name == "pwsh":
		f.Other = true
		f.and(toPowerShell(rest, depth+1))
	case name == "invoke-expression" || name == "iex":
		f.Other = true
		if given := strings.Join(values(rest), " "); given != "" {
			f.and(powershell(given, depth+1))
		} else {
			f.fed = true
		}
	case name == "set-alias" || name == "new-alias" || name == "sal" || name == "nal":
		f.Other, f.hidden, f.loose = true, true, has(rest, "git")
	case name == "start-process" || name == "saps" || name == "start":
		f.Other = true
		f.and(startProcess(rest, depth+1))
	case starters[name] != nil:
		f.Other = true
		f.and(started(name, rest, depth))
	case slices.Contains(shells, name):
		f.Other = true
		f.and(inShell(rest, depth+1))
	case name == "eval":
		f.Other = true
		f.and(text(strings.Join(rest, " "), depth+1))
	case runners[name] != nil:
		f.Other = true
		f.runs(name, rest, depth)
	case name == "git" || name == "gh" || name == "glab" || name == "hub" || strings.HasPrefix(name, "git-"):
		switch {
		case name == "hub" && first(rest) == "pull-request":
			f = Found{PullRequest: true}
		case name == "git" || name == "hub": // which is git with a few more
			f = git(rest, depth)
		case name == "gh" || name == "glab":
			f = hub(name, rest, depth)
		default: // the commands of git are programs too
			f = git(append([]string{name[len("git-"):]}, rest...), depth)
		}
		if !ordinary(args[0]) { // it can do anything
			f.Read, f.Other = false, true
		}
		return f
	case (name == "test" || name == "[") && !onlyTests(rest):
		f.Other = true
	case name == args[0] && slices.Contains(reads, name): // and not a file of the project with that name
		return Found{Read: true}
	default:
		f.Other = true
		if started, ok := launched(name, rest, depth); ok {
			f.more(started)
		} else if goesLive(file) {
			f.deploying(args[0])
		} else {
			f.tool(name, args, depth)
		}
		if name == "outpost" && !showsOutpost(rest) {
			f.Outposts = append(f.Outposts, args[0])
		}
	}
	return f
}

var (
	numbers = regexp.MustCompile(`^-(eq|ne|lt|le|gt|ge|t|v)$`)
	number  = regexp.MustCompile(`^-?[0-9]+$`)
)

// onlyTests says that no shell takes a word of "[ … ]" for something to work out: zsh does that with what is next to -eq.
func onlyTests(words []string) bool {
	for i, w := range words {
		if strings.Contains(w, "[") || hazy(w) {
			return false
		}
		if numbers.MatchString(w) && (i+1 >= len(words) || !number.MatchString(words[i+1]) || w != "-t" && (i == 0 || !number.MatchString(words[i-1]))) {
			return false
		}
	}
	return true
}

// program is the name of a program without what Windows adds to it. There, upper and lower case don't matter.
func program(file string) string {
	name := strings.ToLower(file)
	for _, ending := range []string{".exe", ".cmd", ".bat", ".com", ".ps1"} {
		if short, ok := strings.CutSuffix(name, ending); ok {
			return short
		}
	}
	return name
}

// first is the first word that isn't an option.
func first(args []string) string {
	for _, a := range args {
		if !strings.HasPrefix(a, "-") {
			return a
		}
	}
	return ""
}

func has(args []string, any ...string) bool {
	return slices.ContainsFunc(args, func(a string) bool { return slices.Contains(any, a) })
}

var (
	pushes = regexp.MustCompile(`(?i)\bgit(\.exe)?["']?\s([^;|&\n]*\s)?["']?push\b`)
	begins = regexp.MustCompile(`[;|&\n{}()]+`)
	// where a command can begin in a text, also in quotes and as the value of a variable
	anywhere = regexp.MustCompile("[;|&\\n{}()\"'`=$]+")
	pushing  = regexp.MustCompile(`\bpush\b`)
	saving   = regexp.MustCompile(`\b(commit|merge|rebase|cherry-pick|revert|pull)\b`)
)

// Words that can be in front of a command in a text.
var before = []string{"if", "then", "elif", "else", "while", "until", "do", "!", "time", "exec", "command", "builtin", "echo", "printf", "sudo"}

// roughly is for what isn't written for bash. Then the words between the usual separators have to do.
func roughly(text string, depth int) Found {
	f := Found{Other: true, Push: pushes.MatchString(text)}
	for _, part := range begins.Split(text, -1) {
		args := strings.Fields(strings.NewReplacer(`"`, "", `'`, "", "`", "").Replace(part))
		for len(args) > 0 && slices.Contains(before, args[0]) {
			args = args[1:]
		}
		called := call(args, depth+1)
		called.written(part)
		f.and(called)
	}
	return f
}

// hints finds what a text has of commands anywhere in it. It is for one where something runs that can't be read. When that is a command of git, a word is enough.
func hints(text string, loose bool) (f Found) {
	f.Push = pushes.MatchString(text) || loose && pushing.MatchString(text)
	f.Commit = loose && saving.MatchString(text)
	for _, part := range anywhere.Split(text, -1) {
		args := strings.Fields(part)
		for len(args) > 0 && slices.Contains(before, args[0]) {
			args = args[1:]
		}
		called := call(args, deepest)
		called.written(part)
		f.more(called)
	}
	return f
}
