package memory

import (
	"fmt"
	"path/filepath"
	"strings"
	"unicode"
)

// Tool is the name of the tool with which an agent asks for more.
const Tool = "request_memory"

func (k Kill) what() string {
	switch {
	case k.Agent:
		return "the agent itself"
	case k.What == "":
		return "a command"
	}
	return "“" + k.What + "”"
}

func (k Kill) because() string {
	switch k.Why {
	case Own:
		return fmt.Sprintf("its agent reached its memory limit of %s", Text(k.Limit))
	case All:
		return fmt.Sprintf("all agents together reached their memory limit of %s", Text(k.Limit))
	}
	return "this computer had nearly no memory left"
}

// ForPeople says what happened. Without the name, for an agent of someone else: what that works on is nobody's business here.
func (k Kill) ForPeople(named bool) string {
	if !named && !k.Agent {
		k.What = ""
	}
	return fmt.Sprintf("Ended %s, because %s", k.what(), k.because())
}

// ForAgent is the same for the agent. More says whether it can have a higher limit.
func (k Kill) ForAgent(more bool) string {
	what, why := "A command of yours", ""
	switch {
	case k.Agent:
		what = "Your own program"
	case k.What != "":
		what = "Your command " + k.what()
	}
	switch k.Why {
	case Own:
		why = fmt.Sprintf("You and all that you start can use %s together, and that was reached.", Text(k.Limit))
	case All:
		why = fmt.Sprintf("All agents on this computer can use %s together, and that was reached.", Text(k.Limit))
	default:
		why = "The computer had nearly no memory left."
	}
	text := fmt.Sprintf("From Outpost: %s was ended because of its memory, and not because of a mistake in it. %s Run it in smaller parts, one after another, or with fewer workers.", lower(what), why)
	if k.Why == Own && more {
		text += " When it can't do with less, ask for a higher limit with the tool " + Tool + " of outpost. The person decides about that."
	}
	return text + " This needs no answer in the chat by itself."
}

func lower(text string) string { return strings.ToLower(text[:1]) + text[1:] }

// runs are programs whose name says less than what they run.
var runs = map[string]bool{"node": true, "python": true, "python3": true, "ruby": true, "perl": true, "java": true, "bun": true, "deno": true, "bash": true, "sh": true, "npm": true, "php": true}

// called gives a process the name that people know it by, such as "node vitest.mjs", from its command. What else is in that can be anything, also a password.
func called(name string, arguments []string) string {
	if len(arguments) > 0 && arguments[0] != "" {
		name = filepath.Base(strings.Fields(arguments[0] + " x")[0])
		if runs[name] && len(arguments) > 1 {
			if what := arguments[1]; what != "" && !strings.HasPrefix(what, "-") && !strings.ContainsAny(what, " \n=") {
				name += " " + filepath.Base(what)
			}
		}
	}
	name = strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) {
			return -1
		}
		return r
	}, strings.ToValidUTF8(name, ""))
	if all := []rune(name); len(all) > 60 {
		name = string(all[:60])
	}
	return name
}
