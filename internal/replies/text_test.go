package replies

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestPrinted(t *testing.T) {
	for out, want := range map[string]string{
		"":                                    "",
		" \r\n\t\n":                           "",
		"One\r\nTwo\r\n":                      "One\nTwo",
		"  One\n\n    code\n":                 "One\n\n    code",
		"\x1b[1;32mGreen\x1b[0m \x1b[?25lend": "Green end",
		"\x1b]8;;https://a.example\x07A\x1b]8;;\x07 link": "A link",
		"\x1b]0;Title\x1b\\Text":                          "Text",
		"10%\r50%\rDone":                                  "Done",
		"10%\rDone\r\nNext":                               "Done\nNext",
		"a\x00b\x08c\u009bd":                              "abcd",
		"caf\xe9":                                         "caf\ufffd",
		"left \x1b":                                       "left",
	} {
		if got := printed(out); got != want {
			t.Errorf("%q: %q, not %q", out, got, want)
		}
	}
}

func TestComposed(t *testing.T) {
	text := composed("BRIEF", "PROJECT", []string{"Person: Hi", "Chat agent: Hello"}, "-v is what?", false)
	last := -1
	for _, part := range []string{"BRIEF", "PROJECT", "# What was said in the chat before", "Person: Hi\n\nChat agent: Hello", "# The message that you answer now\n\n-v is what?"} {
		at := strings.Index(text, part)
		if at <= last {
			t.Errorf("%q is at %d, after %d: %s", part, at, last, text)
		}
		last = at
	}
	if text := composed("BRIEF", "", nil, "a\x00b", true); text != "BRIEF\n\nab" {
		t.Errorf("%q", text)
	}
	// Too much of everything: the message and the last of the chat stay
	long := strings.Repeat("é", most)
	text = composed("BRIEF", long, []string{"FIRST" + long, "Chat agent: LAST"}, "NOW"+long, false)
	if len(text) > most || !utf8.ValidString(text) || strings.Contains(text, "FIRST") {
		t.Error(len(text))
	}
	for _, part := range []string{"BRIEF", "too long to be here", "LAST", "now\n\nNOWé"} {
		if !strings.Contains(text, part) {
			t.Error(part)
		}
	}
}

func TestWhatIsKeptOfAChat(t *testing.T) {
	w := &way{}
	for range 100 {
		w.says(person, strings.Repeat("é", 300))
	}
	w.says(itself, "LAST")
	size := 0
	for _, one := range w.before {
		size += len(one)
		if !utf8.ValidString(one) {
			t.Errorf("%q", one)
		}
	}
	if size > told+3 || size < told-1000 || w.before[len(w.before)-1] != "Chat agent: LAST" {
		t.Error(size, len(w.before))
	}
}
