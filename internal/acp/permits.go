package acp

import (
	"cmp"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"maps"
	"net/url"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"unicode"

	"github.com/oknormal/cloudready-outpost/internal/commands"
	"github.com/oknormal/cloudready-outpost/internal/keep"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/sandbox"
)

// Use is one use of a tool, as the agent tells of it. What it says about that is information: the exact command, or the files, count, and not its title.
type Use struct {
	ID        string         `json:"toolCallId"`
	Kind      string         `json:"kind"`
	Title     string         `json:"title"`
	Status    string         `json:"status"`
	Locations []At           `json:"locations"`
	Content   jsontext.Value `json:"content"`
	Input     jsontext.Value `json:"rawInput"`
}

// At is one file.
type At struct {
	Path string `json:"path"`
}

// Command is a use for this command, in this folder.
func Command(id, command, folder string) Use {
	in, _ := json.Marshal(map[string]string{"command": command, "cwd": folder}, json.Deterministic(true))
	return Use{ID: id, Kind: "execute", Title: command, Input: in}
}

// Change is a use for a change of these files.
func Change(id string, paths []string) Use {
	u := Use{ID: id, Kind: "edit", Title: strings.Join(paths, ", ")}
	for _, path := range paths {
		u.Locations = append(u.Locations, At{path})
	}
	return u
}

// with is the same use after the agent said more about it. What isn't in there is as before.
func (u Use) with(more Use) Use {
	if u.Kind != "" && (more.Kind == "" || more.Kind == "other") { // a question about another part of it doesn't make it something else
		more.Kind = u.Kind
	}
	more.Title = cmp.Or(more.Title, u.Title)
	if len(more.Locations) == 0 {
		more.Locations = u.Locations
	}
	if empty(more.Content) {
		more.Content = u.Content
	}
	more.Input = merged(u.Input, more.Input)
	return more
}

// merged has what the agent said last, and from before what it left out, such as the folder of a command.
func merged(before, now jsontext.Value) jsontext.Value {
	if empty(now) || empty(before) {
		if empty(now) {
			return before
		}
		return now
	}
	was, is := read(before), read(now)
	if was == nil || is == nil {
		return now
	}
	for name, v := range is {
		was[name] = v
	}
	both, err := json.Marshal(was, json.Deterministic(true))
	if err != nil {
		return now
	}
	return both
}

// named has the command from its title, when that is the only place where the agent says it, as Gemini CLI does.
func (u Use) named() Use {
	command := strings.TrimSpace(behind.ReplaceAllString(u.Title, ""))
	if u.Kind != "execute" || !empty(u.Input) || !empty(u.Content) || command == "" || sentence(command) || slices.Contains(runners, command) {
		return u
	}
	input, err := json.Marshal(map[string]string{"command": command})
	if err == nil {
		u.Input = input
	}
	return u
}

// behind is what comes after the command in such a title: the folder, and what it is for.
var behind = regexp.MustCompile(`(?s) \[(?:current working directory|in) [^\]]*\](?: \(.*\))?$`)

// about is what somebody said yes to. Some agents ask twice about one use of a tool: whether it may leave the folder, and whether it may run.
// One of the two can leave out that it is in the folder of the project.
func (u Use) about(project string) string {
	if u.ID == "" { // nobody can tell whether it is the same one
		return ""
	}
	in, about := read(u.Input), ""
	paths := u.paths(in, project)
	writes := u.writes(in, paths)
	if u.runs(in, paths) {
		command, ok := in.command()
		if !ok {
			return ""
		}
		folder := commands.In(project, in.folder())
		more, ok := in.others(command)
		if !ok {
			return ""
		}
		if about = u.ID + "\x00" + folder + "\x00" + commands.Having(slices.Concat(in.variables(command), more), command); !writes {
			return about
		}
	} else if !writes && u.Kind != "" && u.Kind != "other" { // nobody looked at a file for these
		return ""
	}
	if len(paths) > 0 {
		return about + "\x00" + u.ID + "\x00" + strings.Join(paths, "\x00")
	}
	return about
}

// changes says that it is about files, by its kind.
func (u Use) changes() bool { return slices.Contains([]string{"edit", "delete", "move"}, u.Kind) }

// writes says that it changes files, also when the agent calls it something else: there is a difference in it, or what comes into a file.
func (u Use) writes(in input, paths []string) bool {
	var content []struct {
		Type string `json:"type"`
	}
	json.Unmarshal(u.Content, &content)
	for _, c := range content {
		if c.Type == "diff" {
			return true
		}
	}
	if u.changes() || slices.ContainsFunc(slices.Collect(maps.Keys(in)), in.saves) {
		return true
	}
	if len(paths) == 0 {
		return false
	}
	return in.brings() || slices.Contains(verbs, in.verb()) && !slices.Contains(looks, in.verb())
}

// brings says that something in it comes into a file.
func (in input) brings() bool {
	for name, value := range in {
		if contents.MatchString(name) && string(value) != "null" || slices.ContainsFunc(in.each(name), input.brings) {
			return true
		}
	}
	return false
}

// each is what a list of files has about them.
func (in input) each(name string) (all []input) {
	if slices.Contains(several, name) && json.Unmarshal(in[name], &all) != nil {
		return nil
	}
	return all
}

// reads says that it only looks at files.
func (u Use) reads(in input, paths []string) bool {
	return !u.writes(in, paths) && !u.runs(in, paths) && (u.Kind == "read" || u.Kind == "search" || slices.Contains(looks, in.verb()))
}

// plainUse says that all that a tool for reading, searching, loading or thinking takes is something that such tools take. Otherwise it could be anything.
func (u Use) plainUse(in input) bool {
	if in == nil {
		return empty(u.Input)
	}
	for name, value := range in {
		if !harmless(name) && !turned.MatchString(string(value)) && !slices.Contains(files, name) && !(name == "command" && slices.Contains(looks, in.verb())) {
			return false
		}
	}
	return true
}

// harmless says that a name of what a tool takes has only words of things that do nothing.
func harmless(name string) bool {
	parts := parts(name)
	return len(parts) > 0 && !isSaving(parts) && !slices.ContainsFunc(parts, func(part string) bool {
		return !slices.Contains(quiet, part) && !slices.Contains(quiet, strings.TrimSuffix(part, "s")) && !number.MatchString(part)
	})
}

// parts are the words of a name, such as output and path of "outputPath".
func parts(name string) []string {
	return strings.FieldsFunc(strings.ToLower(hump.ReplaceAllString(name, "${1}_$2")), func(r rune) bool { return strings.ContainsRune("_-. ", r) })
}

// saves says that this is the name of a file that the tool writes, as in "output_path". Others have a format there.
func (in input) saves(name string) bool {
	parts, value := parts(name), in.text(name)
	if value == "" || !isSaving(parts) {
		return false
	}
	if isFile(parts[len(parts)-1]) {
		return true
	}
	if slices.Contains(formats, strings.ToLower(value)) || aURL.MatchString(value) && !strings.HasPrefix(strings.ToLower(value), "file:") {
		return false
	}
	// "to" and "into" are also for people, places and languages
	return aPath.MatchString(value) && !anAddress.MatchString(value) || slices.ContainsFunc(parts, func(part string) bool { return slices.Contains(saving, part) && part != "to" && part != "into" })
}

func isSaving(parts []string) bool {
	return slices.ContainsFunc(parts, func(part string) bool { return slices.Contains(saving, part) }) && !slices.Contains(how, parts[len(parts)-1])
}

// isFile says that the last word of a name is one for a file.
func isFile(last string) bool {
	last = strings.TrimSuffix(last, "s")
	return last == "filename" || last != "profile" && (strings.HasSuffix(last, "file") || strings.HasSuffix(last, "path"))
}

var (
	// contents are names for what a tool writes.
	contents = regexp.MustCompile(`(?i)^(((new|old|file|insert|replace|replacement|code)_?)?(text|string|str|contents?|code)|(new|old|cell)_?source|(code_?)?(edits?|patch|diff)|insert_?line)$`)
	// quiet are words in the names of what those tools take that do nothing, and turned is a value that only turns something on or off, or counts.
	quiet = strings.Fields(`pattern query queries glob regex regexp url uri include exclude ignore filter limit offset range depth count max min sort order case lang language page format mode type kind name title
		description reason explanation justification prompt question thought thinking think plan todo task step goal summary note topic domain search symbol keyword term agent subagent skill id path dir directory directories folder
		cwd workdir working encoding timeout ms sec seconds and of the to from in is num number total result head tail before after start end first last context character char length size token output file sensitive insensitive
		allowed blocked hidden recursive needed next revise branch view show level detail risk security safety interactive background wait until user model message locale region country`)
	turned = regexp.MustCompile(`^(-?[\d.]+|true|false|null|"[\d.,:-]*"|\[\]|\{\})$`)
	// files are the names for one.
	files = []string{"path", "Path", "file_path", "filePath", "FilePath", "absolute_path", "AbsolutePath", "notebook_path", "source", "destination", "old_path", "new_path", "filename", "fileName", "file_name", "file", "target_file", "targetFile", "TargetFile", "target"}
	// commandKeys are the names under which agents pass a shell command or argv.
	commandKeys = []string{"command", "cmd", "CommandLine", "commandLine", "command_line", "cmdline"}
	// prose are words in the name of a text for people or a model, which can be about a command.
	prose = []string{"title", "description", "reason", "explanation", "justification", "prompt", "question", "thought", "thinking", "message", "summary", "goal", "note", "topic", "query", "body", "comment", "todo", "todos"}
	// folders are the last words in the name of one.
	folders = []string{"dir", "directory", "directorie", "folder", "cwd", "workdir"}
	// saving are words in the name of one that is written, but not when it ends with how that is done.
	saving    = []string{"output", "out", "outfile", "save", "saved", "dest", "dst", "destination", "download", "write", "export", "to", "into"}
	how       = []string{"mode", "format", "type", "style", "limit", "encoding", "count", "lines", "tokens", "length", "size", "id", "language", "schema"}
	aPath     = regexp.MustCompile(`[/\\]|^[^\s]*\.[A-Za-z0-9]{1,8}$`)
	aURL      = regexp.MustCompile(`^(?i)[a-z][a-z0-9+.-]+://`)
	anAddress = regexp.MustCompile(`^[^@/\\\s]+@[^@/\\\s]+\.[A-Za-z]{2,}$`)
	// formats are what else can be under such a name.
	formats = strings.Fields("json jsonl yaml yml xml html csv tsv text txt plain raw markdown md table wide pdf png jpg jpeg svg gif webp base64 stdout stderr console clipboard yes no auto none default")
	// runners are words in the name of what a tool runs, and programs those for the first word of that.
	runners  = []string{"command", "cmd", "commandline", "cmdline", "script", "exec", "execute", "run", "shell", "bash", "line", "keys", "chars", "stdin"}
	programs = []string{"program", "executable", "binary", "bin", "tool", "command", "cmd"}
	// typed are those of what is written somewhere, which is a command when that is a terminal.
	typed = []string{"text", "content", "element"}
	// labels are words in the name of something that is only called so, or how a tool does it. What is under any other name could be a command.
	labels = strings.Fields(`id label tag name ref branch channel status state mode type kind version format encoding timeout language lang locale region country model user agent session decision priority environment`)
	// several are names of a list with more about each file.
	several = []string{"edits", "changes", "files", "operations", "replacements", "patches", "modifications"}
	hump    = regexp.MustCompile(`([a-z0-9])([A-Z])`)
	number  = regexp.MustCompile(`^\d+$`)
)

// verbs are what editors of files take as a command, next to the path, and looks those that change nothing.
var (
	verbs = []string{"view", "create", "str_replace", "insert", "undo_edit", "read", "write", "edit", "delete", "rename", "move"}
	looks = []string{"view", "read"}
)

func (in input) verb() string { return in.text("command", "cmd") }

// runs says that there is a command in it, whatever kind of use the agent calls it.
func (u Use) runs(in input, paths []string) bool {
	if u.Kind == "execute" {
		return true
	}
	if !in.hasCommand() {
		return false
	}
	return !(u.changes() || u.Kind == "read" || len(paths) > 0) || !slices.Contains(verbs, in.verb()) || len(in.words()) > 0
}

// twice says whether this use was just allowed. That counts once.
func (s *Session) twice(about string) bool {
	s.reading.Lock()
	defer s.reading.Unlock()
	if about == "" || !s.allowed[about] {
		return false
	}
	delete(s.allowed, about)
	return true
}

func empty(v jsontext.Value) bool {
	return len(v) == 0 || slices.Contains([]string{"null", "{}", "[]", `""`}, string(v))
}

// wants is what the agent asks permission for.
type wants struct {
	Tool    Use      `json:"toolCall"`
	Options []option `json:"options"`
}

type option struct {
	ID   string `json:"optionId"`
	Kind string `json:"kind"`
}

// choice gives the first option of these kinds. An answer for always is never given: the agent would keep it, whatever the person changes later.
func (w wants) choice(kinds ...string) (string, bool) {
	for _, kind := range kinds {
		if i := slices.IndexFunc(w.Options, func(o option) bool { return o.Kind == kind }); i >= 0 {
			return w.Options[i].ID, true
		}
	}
	return "", false
}

// permission answers a request.
func (s protocolOf) permission(ctx context.Context, l Line, working *sync.WaitGroup) {
	cancelled := map[string]any{"outcome": map[string]any{"outcome": "cancelled"}}
	var w wants
	if json.Unmarshal(l.Params, &w) != nil {
		s.Answer(l, cancelled)
		return
	}
	s.reading.Lock()
	if s.uses == nil {
		s.uses = map[string]Use{}
	}
	w.Tool = s.uses[w.Tool.ID].with(w.Tool)
	if w.Tool.ID != "" {
		s.uses[w.Tool.ID] = w.Tool
	}
	s.reading.Unlock()
	s.Question(ctx, working, w.Tool.named(), func(ctx context.Context, allow bool) {
		kind := "reject_once"
		if allow {
			kind = "allow_once"
		}
		chosen, ok := w.choice(kind)
		if allow && !ok && ctx.Err() == nil {
			s.refuses(w.Tool, "It was allowed once, and the agent only takes a yes for always.")
			chosen, ok = w.choice("reject_once")
		}
		if ctx.Err() != nil || !ok {
			s.Answer(l, cancelled)
			return
		}
		s.Answer(l, map[string]any{"outcome": map[string]any{"outcome": "selected", "optionId": chosen}})
	})
}

// Question is what the agent asks about one use of a tool. That can take as long as the person does, so the answer comes on the side. ctx is over there when the
// turn ended meanwhile.
func (s *Session) Question(ctx context.Context, working *sync.WaitGroup, u Use, answer func(ctx context.Context, allow bool)) {
	ctx, over := s.opens(ctx)
	working.Go(func() {
		defer over()
		about, v := u.about(s.Project.Now()), keep.Verdict{Allow: true}
		if !s.twice(about) {
			if v = s.decide(ctx, u); v.Allow && about != "" {
				s.reading.Lock()
				if s.allowed == nil {
					s.allowed = map[string]bool{}
				}
				s.allowed[about] = true
				s.reading.Unlock()
			}
		}
		if s.asked != nil {
			s.asked(u)
		}
		if !v.Allow && ctx.Err() == nil {
			s.refuses(u, v.Why)
		}
		answer(ctx, v.Allow)
	})
}

func (s *Session) refuses(u Use, why string) {
	s.Host.Log("Refused %q: %s", u.Title, why)
	s.reading.Lock()
	defer s.reading.Unlock()
	s.nos = append(s.nos, why)
}

// opens is for one question, which ends with its turn.
func (s *Session) opens(ctx context.Context) (context.Context, func()) {
	ctx, stop := context.WithCancel(ctx)
	s.reading.Lock()
	defer s.reading.Unlock()
	if s.open == nil {
		s.open = map[int]context.CancelFunc{}
	}
	s.number++
	n := s.number
	if s.open[n] = stop; s.stopped { // what the agent asks before it hears of that
		stop()
	}
	return ctx, func() {
		s.reading.Lock()
		defer s.reading.Unlock()
		delete(s.open, n)
		stop()
	}
}

// withdraw takes back every question that is open, because its turn is over, and all that was allowed in it and didn't happen.
func (s *Session) withdraw() {
	s.reading.Lock()
	for _, stop := range s.open {
		stop()
	}
	clear(s.open)
	s.reading.Unlock()
	if s.Agent != nil {
		s.Forget()
	}
}

// gate is about a command that comes to the gate of the sandbox. It is a question of this turn too.
func (s *Session) gate(ctx context.Context, is sandbox.Command) sandbox.Answer {
	ctx, over := s.opens(ctx)
	defer over()
	answer := s.Gate(ctx, is)
	if t, ok := s.Host.(*tester); ok && answer.Allow {
		if text, clear := commands.Started(is.Argv); clear && text == "outpost status" {
			t.mu.Lock()
			defer t.mu.Unlock()
			if t.allowCommand != "outpost status" || t.isolatedStatus || is.Folder != t.folder || s.Box == nil || s.Box.Self() != "/run/cloudready-outpost" || answer.Run != "" {
				return sandbox.Answer{Why: "No isolated status probe available."}
			}
			// The Linux sandbox mounts this exact executable in the command
			// namespace. Bypass PATH, login scripts and the user's store.
			t.isolatedStatus = true
			answer.Run = `home=$(/usr/bin/mktemp -d /tmp/outpost-status.XXXXXXXX) || exit 1
trap '/usr/bin/rmdir "$home"' EXIT
OUTPOST_HOME="$home" OUTPOST_TRIAL_STATUS=1 /run/cloudready-outpost status`
		}
	}
	return answer
}

// decide says whether it may do that. How a tool of the agent is called and what it takes is up to the agent. What isn't understood only goes through where that
// permission is set to Allow, or where the sandbox holds it.
func (s *Session) decide(ctx context.Context, u Use) keep.Verdict {
	yes := keep.Verdict{Allow: true}
	may := s.Host.May().Permissions
	in, project := read(u.Input), s.Project.Now()
	paths := u.paths(in, project)
	writes := u.writes(in, paths)
	if u.runs(in, paths) {
		v := yes
		command, ok := in.command()
		var set []string
		if ok && s.Box != nil { // the gate sees all of it once it runs
			set = slices.DeleteFunc(in.variables(command), func(e string) bool { return !sandbox.Reaches(e, command) })
		} else if ok {
			var more []string
			more, ok = in.others(command)
			set = append(in.variables(command), more...)
		}
		if ok && s.Box == nil && commands.Lone(command) && !commands.Look(command).Has(u.titled()) {
			ok = false
		}
		if ok {
			v = s.Asked(ctx, command, in.folder(), set...)
		} else if !(s.Box != nil && may.Commands != protocol.Never) && // the gate sees which one it is
			!(may.Commands == protocol.Allow && may.Commit == protocol.Allow && may.Deploy == protocol.Allow) {
			v = keep.No("It isn't clear which command this is about.")
		}
		if !v.Allow || !writes {
			return v
		}
	}
	for _, path := range paths {
		if _, clear := keep.Where(project, path); !clear {
			return keep.No("It isn't clear where %s leads, because it goes through a link and up again.", path)
		}
	}
	what := cmp.Or(u.Title, "A tool")
	if !empty(u.Input) {
		what += " " + string(u.Input)
	}
	kind, known := u.Kind, u.plainUse(in)
	switch {
	case writes:
		for _, of := range needsOf(u.onGitHub()) {
			if v := s.Permitted(ctx, of, what, project); !v.Allow {
				return v
			}
		}
		if len(paths) == 0 {
			if may.Edit == protocol.Allow {
				return yes
			}
			return keep.No("It isn't clear which file this is about.")
		}
		return s.Files(ctx, paths, true)
	case known && (kind == "read" || kind == "search" || len(paths) > 0 && slices.Contains(looks, in.verb())):
		if s.Box != nil { // it opens what is in there, and nothing else
			if s.Job.By != "" { // also its login, and what its program keeps of the chats of who runs the computer
				for _, path := range paths {
					if v := s.Place(path); !v.Allow {
						return v
					}
				}
			}
			return yes
		}
		if len(paths) > 0 {
			return s.Files(ctx, paths, false)
		}
		if may.Edit == protocol.Never {
			return s.NotAllowed("read and edit files")
		}
		return yes
	case len(paths) > 0: // such as what it loads into a file
		needs, runs := u.hidden()
		for _, of := range needs { // so that nobody is asked about the file first
			if now := s.Host.May().Of(of); now != protocol.Allow && now != protocol.Ask {
				return s.Permitted(ctx, of, what, project)
			}
		}
		if v := s.Files(ctx, paths, true); !v.Allow || known || (u.Kind == "" || u.Kind == "other") && !runs && len(needs) == 0 {
			return v
		}
	case known && slices.Contains([]string{"fetch", "think", "switch_mode"}, kind):
		return yes
	}
	if s.ours(u.Title) { // Outpost looks at each call of these itself
		return yes
	}
	needs, _ := u.hidden()
	needs = append(needs, protocol.AskedCommands)
	for _, of := range needs {
		if now := s.Host.May().Of(of); now != protocol.Allow && now != protocol.Ask {
			return s.Permitted(ctx, of, what, project)
		}
	}
	for _, of := range needs {
		if s.Host.May().Of(of) != protocol.Allow {
			return s.Permitted(ctx, of, what, project)
		}
	}
	return yes
}

// hidden is what a tool that nobody knows needs besides commands, because it runs a command that needs it, what matters most first. It `runs` something when the
// name of what it takes says so.
func (u Use) hidden() (needs []protocol.Asked, runs bool) {
	var is commands.Found
	look := func(text string) { is = is.And(commands.Look(text)) }
	var in func(v jsontext.Value, as sort)
	in = func(v jsontext.Value, as sort) {
		var text string
		var several []jsontext.Value
		if json.Unmarshal(v, &text) == nil {
			if as == aCommand {
				runs = runs || text != ""
				look(text)
			} else if !as.skips(text) {
				is = is.And(guess(text))
			}
			return
		}
		if json.Unmarshal(v, &several) == nil {
			var argv []string
			if as >= anything && json.Unmarshal(v, &argv) == nil {
				is = is.And(commands.Called(argv))
			}
			for _, one := range several {
				in(one, as)
			}
			return
		}
		all := read(v)
		for _, name := range programs {
			program := all.text(name)
			if program == "" {
				continue
			}
			line := program
			for _, name := range all.words() {
				line += " " + strings.Join(texts(all[name], aCommand), " ")
			}
			look(line)
			for other, one := range all {
				if other != name {
					look(program + " " + strings.Join(texts(one, sortOf(other, anything)), " "))
				}
			}
		}
		for name, one := range all {
			in(one, sortOf(name, as))
		}
	}
	if empty(u.Input) {
		if !sentence(u.Title) {
			look(u.Title)
		}
	}
	is = is.And(u.titled())
	as := anything
	if json.Unmarshal(u.Input, new(string)) == nil {
		as = aCommand
	}
	in(u.Input, as)
	return needsOf(is), runs
}

// needsOf are the permissions besides commands, what matters most first.
func needsOf(is commands.Found) (needs []protocol.Asked) {
	for _, one := range []struct {
		has bool
		of  protocol.Asked
	}{{is.Deploy, protocol.AskedDeploy}, {is.Push || is.Merge, protocol.AskedPushMain}, {is.PullRequest, protocol.AskedPullRequest}, {is.Commit, protocol.AskedCommit}} {
		if one.has {
			needs = append(needs, one.of)
		}
	}
	return needs
}

// titled is what the name of a tool says, such as mcp__git__git_commit or "git: git push", also together with its command, such as "apply" for one of Terraform.
func (u Use) titled() (is commands.Found) {
	words := strings.FieldsFunc(u.Title, func(r rune) bool { return strings.ContainsRune(" _:./", r) })
	for i := range words {
		is = is.And(guess(strings.Join(words[i:], " ")))
	}
	if command := read(u.Input).verb(); command != "" && commands.Lone(command) {
		for _, word := range words {
			for _, word := range parts(word) {
				is = is.And(guess(word + " " + command))
			}
		}
	}
	return is.And(u.onGitHub())
}

// guess looks at what could be a command, or only be about one.
func guess(text string) commands.Found {
	if sentence(text) {
		return commands.Found{}
	}
	is := commands.Look(magic.ReplaceAllString(text, "$1"))
	if !slices.ContainsFunc(is.Deploys, func(words string) bool { return strings.Contains(words, " ") }) { // "deploy" alone is a word like others
		is.Deploy = false
	}
	return is
}

func (u Use) onGitHub() (is commands.Found) {
	for _, one := range onGitHub {
		if one.name.MatchString(u.Title) {
			is = is.And(one.is)
		}
	}
	return is
}

// onGitHub are the tools of GitHub's own server that change a repository there.
var onGitHub = []struct {
	name *regexp.Regexp
	is   commands.Found
}{
	{regexp.MustCompile(`(^|[^a-z])(push_files|(create_or_update|create|update|delete)_file|create_branch)$`), commands.Found{Push: true}},
	{regexp.MustCompile(`(^|[^a-z])create_pull_request$`), commands.Found{PullRequest: true}},
	{regexp.MustCompile(`(^|[^a-z])merge_pull_request$`), commands.Found{Merge: true}},
}

// magic is how a notebook begins a line for a shell.
var magic = regexp.MustCompile(`(?m)(^\s*)!+`)

// sentence says that this is written for people, and is no command: neither a variable in front of one, nor several of PowerShell.
func sentence(text string) bool {
	first, _, _ := strings.Cut(strings.TrimSpace(text), " ")
	return first == "" || unicode.IsUpper([]rune(first)[0]) && !strings.ContainsAny(first, "=-") && !strings.ContainsAny(text, ";|&\r\n")
}

// sort is what something is, by its name.
type sort int

const (
	aText    sort = iota // for people or a model, or where something is
	aTyped               // the same, unless it ends with Enter
	aLabel               // a word that means nothing to a shell
	anything             // nobody knows, so it could be a command
	aCommand
)

// sortOf is that of what has this name in something else.
func sortOf(name string, in sort) sort {
	parts := parts(name)
	has := func(words []string) bool {
		return slices.ContainsFunc(parts, func(part string) bool {
			return slices.Contains(words, part) || slices.Contains(words, strings.TrimSuffix(part, "s"))
		})
	}
	switch {
	case len(parts) > 0 && strings.TrimSuffix(parts[len(parts)-1], "s") == "id":
		return min(in, aLabel)
	case has(runners):
		return aCommand
	case isProse(parts) || len(parts) > 0 && (isFile(parts[len(parts)-1]) || slices.Contains([]string{"url", "uri", "href"}, parts[len(parts)-1])):
		return aText
	case has(typed):
		return min(in, aTyped)
	case has(labels):
		return min(in, aLabel)
	}
	return in
}

// skips says that nobody has to look at this text. A label is one word.
func (s sort) skips(text string) bool {
	entered := strings.HasSuffix(text, "\n") || strings.HasSuffix(text, "\r")
	return s == aText || s == aTyped && !entered || s == aLabel && !strings.ContainsAny(strings.TrimSpace(text), " \t\r\n")
}

// texts are all in a value that could be a command, or a part of one.
func texts(v jsontext.Value, as sort) (list []string) {
	var text string
	var several []jsontext.Value
	if json.Unmarshal(v, &text) == nil {
		if text != "" && !as.skips(text) {
			list = append(list, text)
		}
	} else if json.Unmarshal(v, &several) == nil {
		for _, one := range several {
			list = append(list, texts(one, as)...)
		}
	} else {
		in := read(v)
		for _, name := range slices.Sorted(maps.Keys(in)) {
			list = append(list, texts(in[name], sortOf(name, as))...)
		}
	}
	return list
}

// served is how agents name a tool of a server, such as "mcp__cloudready__reply" or "outpost: push".
var served = regexp.MustCompile(`^(?:mcp)?[_\-:./ ]*(cloudready(?:-chat)?|` + keep.Own + `)[_\-:./ ]+([a-z][a-z_]*)$`)

// ours says whether a tool is one that the agent has from Outpost, and not one that only begins like it.
func (s *Session) ours(title string) bool {
	is := served.FindStringSubmatch(strings.ToLower(title))
	if is == nil {
		return false
	}
	if is[1] == keep.Own {
		return s.Offers(is[2])
	}
	return s.tools == nil || s.serves != nil || s.tools.Has(is[2])
}

// input is what a tool of the agent takes. The names are those that agents use for the same things.
type input map[string]jsontext.Value

func read(v jsontext.Value) (in input) {
	json.Unmarshal(v, &in)
	return in
}

func (in input) text(names ...string) string {
	for _, name := range names {
		var text string
		if json.Unmarshal(in[name], &text) == nil && text != "" {
			return text
		}
	}
	return ""
}

// variables are those that it sets for its command, as NAME=value, as far as they count.
func (in input) variables(command string) (list []string) {
	counts := func(e string) bool { return sandbox.Shows(e, command) }
	for _, name := range []string{"env", "environment"} {
		if empty(in[name]) {
			continue
		}
		var set map[string]jsontext.Value
		var pairs []struct{ Name, Value jsontext.Value }
		var lines []string
		if json.Unmarshal(in[name], &set) == nil {
			for name, value := range set {
				lines = append(lines, name+"="+plain(value))
			}
		} else if json.Unmarshal(in[name], &pairs, json.MatchCaseInsensitiveNames(true)) == nil {
			for _, p := range pairs {
				lines = append(lines, plain(p.Name)+"="+plain(p.Value))
			}
		} else if lines = nil; json.Unmarshal(in[name], &lines) != nil { // it isn't clear what the agent makes of it
			list = append(list, name+"="+string(in[name]))
			continue
		}
		list = append(list, slices.DeleteFunc(lines, func(e string) bool { return !counts(e) })...)
	}
	slices.Sort(list)
	return list
}

// plain is a value as a text, whatever it is.
func plain(v jsontext.Value) string {
	var text string
	if json.Unmarshal(v, &text) == nil {
		return text
	}
	return string(v)
}

func (in input) hasCommand() bool {
	for _, name := range commandKeys {
		if !empty(in[name]) {
			return true
		}
	}
	return false
}

// command is a text for a shell, or a program with its arguments.
func (in input) command() (string, bool) {
	var seen string
	for _, name := range commandKeys {
		if empty(in[name]) {
			continue
		}
		raw := string(in[name])
		if seen != "" && seen != raw {
			return "", false
		}
		seen = raw
	}
	for _, name := range commandKeys {
		var argv []string
		if json.Unmarshal(in[name], &argv) == nil && len(argv) > 0 {
			if len(in.words()) > 0 {
				return "", false
			}
			return commands.Started(argv)
		}
	}
	text := in.text(commandKeys...)
	if strings.TrimSpace(text) == "" {
		return "", false
	}
	joined := text // as a shell reads it when the agent only puts the words behind each other
	for _, name := range in.words() {
		var line string
		var args []string
		switch {
		case json.Unmarshal(in[name], &line) == nil:
			text += " " + line
			joined += " " + line
		case json.Unmarshal(in[name], &args) != nil:
			return "", false
		default:
			joined += " " + strings.Join(args, " ")
			if commands.Lone(text) {
				started, ok := commands.Started(append([]string{text}, args...))
				if !ok {
					return "", false
				}
				text = started
			} else if more, ok := commands.Quoted(args); ok {
				text += " " + more
			} else {
				return "", false
			}
		}
	}
	return text, commands.Look(text).Has(commands.Look(joined))
}

// words are the names of what comes behind a program, in their order.
func (in input) words() (names []string) {
	for _, name := range slices.Sorted(maps.Keys(in)) {
		var line string
		var args []string
		sure := slices.Contains([]string{"args", "arguments", "argv"}, strings.ToLower(name))
		switch {
		case empty(in[name]) || !slices.ContainsFunc(parts(name), func(part string) bool { return slices.Contains(ofWords, part) }):
		case sure || json.Unmarshal(in[name], &args) == nil || json.Unmarshal(in[name], &line) == nil: // options can also be how it runs
			names = append(names, name)
		}
	}
	slices.SortStableFunc(names, func(a, b string) int {
		return cmp.Compare(slices.Index(ofWords, parts(a)[0]), slices.Index(ofWords, parts(b)[0]))
	})
	return names
}

var ofWords = []string{"subcommand", "option", "options", "flag", "flags", "param", "params", "parameter", "parameters", "arg", "args", "argument", "arguments", "argv"}

// others is what else comes with a command and can matter for it, as NAME=value, for the person to see. It isn't clear when that is a command too, for which more
// is needed, or when it makes another one of this command.
func (in input) others(command string) (list []string, clear bool) {
	is := commands.Look(command)
	for _, name := range slices.Sorted(maps.Keys(in)) {
		parts := parts(name)
		if len(parts) == 0 || empty(in[name]) || slices.Contains(commandKeys, name) || slices.Contains([]string{"env", "environment"}, name) || slices.Contains(in.words(), name) || isProse(parts) ||
			slices.Contains(folders, strings.TrimSuffix(parts[len(parts)-1], "s")) || turned.MatchString(string(in[name])) || name == "shell" && commands.IsShell(in.text(name)) {
			continue
		}
		last := parts[len(parts)-1]
		as, file := sortOf(name, anything), isFile(last) || last == "url" || last == "uri" || slices.Contains(files, name) && strings.ContainsAny(in.text(name), `/\`)
		if file {
			as = anything
		}
		all := texts(in[name], as)
		if len(all) == 0 { // a label, which can only be the next word of a program that has none yet
			if value := in.text(name); parts[len(parts)-1] != "id" && value != "" && commands.Lone(command) && !is.Has(commands.Look(command+" "+value)) {
				return nil, false
			}
			continue
		}
		again := !slices.ContainsFunc(all, func(text string) bool { return !strings.Contains(command, text) }) // some say the parts of their command once more
		if !(again && as == aCommand) && !is.Has(commands.Look(command+" "+strings.Join(all, " "))) || !file && slices.ContainsFunc(all, func(text string) bool { return !is.Has(commands.Look(text)) }) {
			return nil, false
		}
		if file && is.Read || again && as == aCommand {
			continue
		}
		list = append(list, name+"="+plain(in[name]))
	}
	return list, true
}

func isProse(parts []string) bool {
	return slices.ContainsFunc(parts, func(part string) bool { return slices.Contains(prose, part) })
}

func (in input) folder() string {
	return in.text("cwd", "Cwd", "workdir", "working_directory", "workingDirectory", "WorkingDirectory", "directory", "Directory", "dir_path")
}

// files are what it has under the name of one, also several, and those with more about each. `withFolders`, those count too.
func (in input) files(withFolders bool) (list []string) {
	var under func(v jsontext.Value)
	under = func(v jsontext.Value) {
		var text string
		var several []jsontext.Value
		if empty(v) {
			return
		}
		if json.Unmarshal(v, &text) == nil {
			list = append(list, text)
		} else if json.Unmarshal(v, &several) == nil {
			for _, one := range several {
				under(one)
			}
		} else if more := read(v); more != nil {
			list = append(list, more.files(withFolders)...)
		}
	}
	for _, name := range files {
		under(in[name])
	}
	for _, name := range []string{"uri", "url", "file_uri", "fileUri"} {
		if at, err := url.Parse(in.text(name)); err == nil && at.Scheme == "file" {
			list = append(list, at.Path)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(in)) {
		parts := parts(name)
		if slices.Contains(files, name) || len(parts) == 0 {
			continue
		}
		last := strings.TrimSuffix(parts[len(parts)-1], "s")
		if isFile(last) || in.saves(name) || withFolders && slices.Contains(folders, last) {
			under(in[name])
		} else {
			for _, one := range in.each(name) {
				list = append(list, one.files(withFolders)...)
			}
		}
	}
	return list
}

// paths are all files that it names, wherever it does. Some name one twice, and once from the folder of the project.
func (u Use) paths(in input, project string) (list []string) {
	whole := func(path string) string { return commands.In(project, path) }
	add := func(path string) {
		if path != "" && !slices.ContainsFunc(list, func(has string) bool { return whole(has) == whole(path) }) {
			list = append(list, path)
		}
	}
	for _, at := range u.Locations {
		add(at.Path)
	}
	var content []struct {
		Type string `json:"type"`
		Path string `json:"path"`
	}
	json.Unmarshal(u.Content, &content)
	for _, c := range content {
		if c.Type == "diff" {
			add(c.Path)
		}
	}
	for _, path := range in.files(u.Kind != "execute" && !in.hasCommand()) {
		add(path)
	}
	if u.changes() { // whatever is under such a name is a file then
		for _, name := range slices.Sorted(maps.Keys(in)) {
			if value := in.text(name); isSaving(parts(name)) && !slices.Contains(formats, strings.ToLower(value)) {
				add(value)
			}
		}
	}
	if u.Kind == "delete" || u.Kind == "move" { // of a folder too
		return list
	}
	all := slices.Clone(list)
	return slices.DeleteFunc(list, func(folder string) bool { // some name the folder of the file too
		return slices.ContainsFunc(all, func(path string) bool { return filepath.Dir(whole(path)) == whole(folder) })
	})
}
