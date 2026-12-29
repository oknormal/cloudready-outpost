package settings

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestWords(t *testing.T) {
	home, _ := os.UserHomeDir()
	for line, want := range map[string][]string{
		"quill serve --acp":             {"quill", "serve", "--acp"},
		"  ~/bin/quill   ~ a~b ":        {home + "/bin/quill", home, "a~b"},
		`quill 'two words' "it's" ''`:   {"quill", "two words", "it's", ""},
		`quill a\ b "a \"b\" \\ c" \'`:  {"quill", "a b", `a "b" \ c`, "'"},
		`"C:\Program Files\q.exe" C:\x`: {`C:\Program Files\q.exe`, `C:\x`},
		`quill '$HOME' '|' \; --x=1`:    {"quill", "$HOME", "|", ";", "--x=1"},
		`quill --name="a b"c`:           {"quill", "--name=a bc"},
	} {
		if got, err := Words(line); err != nil || !slices.Equal(got, want) {
			t.Errorf("%s: %q %v", line, got, err)
		}
	}
	for _, line := range []string{"", "  ", "quill | tee x", "quill && rm x", "quill > x", "quill $KEY", `quill "$KEY"`, "quill `x`", "(quill)", "quill 'x", `quill "x`, "KEY=1 quill", "quill\nother", "quill; other", "quill &"} {
		if got, err := Words(line); err == nil {
			t.Errorf("%s: %q", line, got)
		}
	}
	for _, words := range [][]string{{"/bin/quill", "two words", "; rm -rf ~", "it's", `a\b`, "~", "$x", ""}, {`C:\Users\Nora\quill.exe`, `C:\Program Files\q.exe`, `C:\x\`, `\\server\x`, `a\$b`}} {
		if got, err := Words(Line(words)); err != nil || !slices.Equal(got, words) {
			t.Errorf("%s: %q %v", Line(words), got, err)
		}
	}
	if said := Line([]string{"a\u202eb"}); strings.Contains(said, "\u202e") {
		t.Error(said)
	}
}

func TestChangingOneAgent(t *testing.T) {
	quill := Kind{ID: "quill", Name: "Quill", Way: WayACP, Command: []string{filepath.Join(string(filepath.Separator), "quill")}, On: true, Can: Untried()}
	is := func(all []Kind, want string) {
		t.Helper()
		said := []string{}
		for _, k := range tidied(all) {
			one := k.ID
			for _, x := range []struct {
				is   bool
				said string
			}{{k.On, " on"}, {k.First, " first"}, {k.Others, " others"}} {
				if x.is {
					one += x.said
				}
			}
			said = append(said, one)
		}
		if got := strings.Join(said, ", "); got != want {
			t.Errorf("%s, not %s", got, want)
		}
	}
	all := tidied([]Kind{quill})
	for _, one := range []struct{ id, what, want string }{
		{"quill", MakeFirst, "claude-code on others, quill on first"},
		{"Quill", ForOthers, "claude-code on others, quill on first others"},
		{"quill", TurnOff, "claude-code on first others, quill others"},
		{"QUILL", TurnOn, "claude-code on first others, quill on others"},
		{"quill", ForMe, "claude-code on first others, quill on"},
		{"claude-code", TurnOff, "claude-code others, quill on first"},
		{"quill", Remove, "claude-code others"},
	} {
		k, err := ChangeKind(&all, one.id, one.what)
		if err != nil || k.ID == "" {
			t.Fatalf("%+v: %v", one, err)
		}
		all = tidied(all)
		is(all, one.want)
	}
	for _, one := range [][2]string{{"claude-code", Remove}, {"claude-code", MakeFirst}, {"nobody", TurnOn}, {"claude-code", "eat"}} {
		if _, err := ChangeKind(&all, one[0], one[1]); err == nil {
			t.Errorf("%v worked", one)
		}
	}
}
