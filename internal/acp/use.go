package acp

import (
	"cmp"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"maps"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/oknormal/cloudready-outpost/internal/commands"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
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
