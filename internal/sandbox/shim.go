package sandbox

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Behind gives what a script of npm, pnpm or Yarn starts, for a program with its arguments on Windows. They put such a script for cmd.exe beside each program that
// they install. The sandbox gives an agent no shell that could run one, and cmd.exe would take a part of an argument for a command. Anything else stays as it is.
//
// Another script for cmd.exe only runs without the sandbox, and only with arguments in which there is nothing for cmd.exe.
func Behind(argv []string, boxed bool) ([]string, error) {
	path := argv[0]
	if !strings.EqualFold(filepath.Ext(path), ".cmd") && !strings.EqualFold(filepath.Ext(path), ".bat") {
		return argv, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	folder := filepath.Dir(path)
	if start := shim(string(data), folder); start != nil {
		return append(start, argv[1:]...), nil
	}
	if boxed {
		return nil, fmt.Errorf("%s is a script for cmd.exe, which the sandbox has no place for. Add the program that it starts in place of it", path)
	}
	for _, arg := range argv[1:] {
		if strings.ContainsAny(arg, "\"%!&|<>^()\r\n") {
			return nil, fmt.Errorf("%s is a script for cmd.exe, which could take a part of what it is given for a command. Add the program that it starts in place of it", path)
		}
	}
	return argv, nil
}

// shim is the program with its first arguments that such a script starts, or nil when it isn't one that is understood, or that isn't there.
func shim(script, folder string) []string {
	if len(script) > 10_000 {
		return nil
	}
	line := ""
	for l := range strings.Lines(script) {
		if strings.Contains(l, "%*") { // the last one is for a node from PATH, and the others for one beside it
			line = l
		}
	}
	line, _, _ = strings.Cut(line, "%*")
	if i := strings.LastIndexAny(line, "&("); i >= 0 {
		line = line[i+1:]
	}
	line = strings.TrimLeft(line, "@ \t")
	var argv []string
	for line = strings.TrimSpace(line); line != ""; line = strings.TrimSpace(line) {
		var word string
		if line[0] == '"' {
			var closed bool
			if word, line, closed = strings.Cut(line[1:], `"`); !closed {
				return nil
			}
		} else if i := strings.IndexAny(line, " \t"); i >= 0 {
			word, line = line[:i], line[i:]
		} else {
			word, line = line, ""
		}
		if word == "%_prog%" {
			word = "node"
		}
		for _, here := range []string{`%~dp0\`, `%dp0%\`, `%~dp0`, `%dp0%`} {
			if rest, ok := strings.CutPrefix(word, here); ok {
				word = filepath.Join(folder, filepath.FromSlash(strings.ReplaceAll(rest, `\`, "/")))
				break
			}
		}
		if strings.ContainsAny(word, `"%!^<>|`) {
			return nil
		}
		argv = append(argv, word)
	}
	if len(argv) == 0 {
		return nil
	}
	if !filepath.IsAbs(argv[0]) {
		if strings.ContainsAny(argv[0], `\/`) || len(argv) < 2 {
			return nil
		}
		if beside := filepath.Join(folder, argv[0]+".exe"); exists(beside) {
			argv[0] = beside
		} else if found, err := exec.LookPath(argv[0]); err == nil && filepath.IsAbs(found) {
			argv[0] = found
		} else {
			return nil
		}
	}
	if ext := strings.ToLower(filepath.Ext(argv[0])); ext == ".cmd" || ext == ".bat" {
		return nil
	}
	if !exists(argv[0]) || strings.EqualFold(strings.TrimSuffix(filepath.Base(argv[0]), filepath.Ext(argv[0])), "node") && !filepath.IsAbs(argv[len(argv)-1]) {
		return nil
	}
	for _, word := range argv {
		if filepath.IsAbs(word) && !exists(word) {
			return nil
		}
	}
	return argv
}
