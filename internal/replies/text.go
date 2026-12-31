package replies

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Who said something, as CloudReady calls them too.
const (
	person = "Person"
	itself = "Chat agent"
)

// goesOn takes the place of a message, when the last one has no answer because Outpost ended.
const goesOn = "The last message of the person above has no answer yet, because you were ended while you worked on it. Look how far that got, finish it, and answer."

// composed is all that it gets to read, with what counts most at the end. It never begins with a "-", which programs take for one of their options.
func composed(brief, project string, before []string, message string, helps bool) string {
	b := strings.Builder{}
	add := func(text string) {
		if text = strings.TrimSpace(text); text != "" {
			b.WriteString(text + "\n\n")
		}
	}
	message = firstOf(message, most*2/3)
	room := most - len(brief) - len(message) - 500
	said := strings.Join(before, "\n\n")
	said = lastOf(said, max(0, min(told, room)))
	if room -= len(said); len(project) > room { // a part of it could say the opposite of all of it
		project = "The instructions of the project are too long to be here. Read its CLAUDE.md or AGENTS.md first."
	}
	add(brief)
	add(project)
	if said != "" {
		add("# What was said in the chat before\n\n\"" + itself + "\" is you. The last comes at the end.")
		add(said)
	}
	if !helps { // otherwise the message says it, see keep.Asked
		add("# The message that you answer now")
	}
	add(message)
	return strings.TrimSpace(strings.ReplaceAll(b.String(), "\x00", ""))
}

func firstOf(text string, most int) string {
	if len(text) <= most {
		return text
	}
	for most > 0 && !utf8.RuneStart(text[most]) {
		most--
	}
	return text[:most] + "…"
}

func lastOf(text string, most int) string {
	if len(text) <= most {
		return text
	}
	at := len(text) - most
	for at < len(text) && !utf8.RuneStart(text[at]) {
		at++
	}
	if at == len(text) {
		return ""
	}
	return "…" + text[at:]
}

// escapes are the colours and all else that a program writes for a terminal.
var escapes = regexp.MustCompile(`\x1b(\[[0-?]*[ -/]*[@-~]|[\]PX^_][^\x07\x1b]*(\x07|\x1b\\)?|[ -/]*[0-~])`)

// printed is what a program wrote as people would have seen it: without colours, and of a line that was written again and again, such as a progress, the last.
func printed(out string) string {
	out = strings.ReplaceAll(escapes.ReplaceAllString(strings.ToValidUTF8(out, "\ufffd"), ""), "\r\n", "\n")
	lines := strings.Split(out, "\n")
	for i, line := range lines {
		line = strings.TrimRight(line, "\r")
		line = line[strings.LastIndex(line, "\r")+1:]
		lines[i] = strings.TrimRight(strings.Map(func(r rune) rune {
			if r != '\t' && unicode.IsControl(r) {
				return -1
			}
			return r
		}, line), " \t")
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}
