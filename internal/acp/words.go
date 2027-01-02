package acp

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"maps"
	"regexp"
	"slices"
	"strings"
)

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

func isProse(parts []string) bool {
	return slices.ContainsFunc(parts, func(part string) bool { return slices.Contains(prose, part) })
}
