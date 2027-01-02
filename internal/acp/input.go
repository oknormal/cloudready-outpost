package acp

import (
	"cmp"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"maps"
	"net/url"
	"slices"
	"strings"

	"github.com/oknormal/cloudready-outpost/internal/commands"
	"github.com/oknormal/cloudready-outpost/internal/sandbox"
)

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

func (in input) verb() string { return in.text("command", "cmd") }

func empty(v jsontext.Value) bool {
	return len(v) == 0 || slices.Contains([]string{"null", "{}", "[]", `""`}, string(v))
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
