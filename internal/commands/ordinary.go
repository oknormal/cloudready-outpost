package commands

import (
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

// system are the folders with the programs of the computer, which no agent can change.
var system = []string{"/bin", "/usr/bin", "/usr/local/bin", "/sbin", "/usr/sbin", "/opt/homebrew/bin", "/opt/local/bin", "/snap/bin", "/run/current-system/sw/bin"}

// onWindows is changed by tests.
var onWindows = runtime.GOOS == "windows"

// ofWindows are the same there, also as they are written in PowerShell.
func ofWindows() (in []string) {
	for _, name := range []string{"SystemRoot", "ProgramFiles", "ProgramFiles(x86)", "ProgramW6432"} {
		in = append(in, os.Getenv(name), "$env:"+name, "${env:"+name+"}")
	}
	return append(in, `C:\Windows`, `C:\Program Files`, `C:\Program Files (x86)`)
}

// real is a program without the links in its path, as the sandbox names it.
func real(program string) string {
	if at, err := filepath.EvalSymlinks(program); err == nil {
		program = at
	}
	return strings.ReplaceAll(program, `\`, "/")
}

// ordinary says whether a program is the one that its name stands for: it comes with the name alone, is a part of the computer, or is what that name starts. Any
// other one can do something else, whatever it is called.
func ordinary(program string) bool {
	at := strings.ReplaceAll(program, `\`, "/")
	if !strings.Contains(at, "/") {
		return true
	}
	if path.Clean(at) != at {
		return false
	}
	if slices.Contains(system, path.Dir(at)) {
		return true
	}
	if onWindows {
		for _, in := range ofWindows() {
			in = strings.ReplaceAll(in, `\`, "/")
			if in != "" && len(at) > len(in) && strings.EqualFold(at[:len(in)+1], in+"/") {
				return true
			}
		}
	}
	found, err := exec.LookPath(path.Base(at))
	if err != nil {
		return false
	}
	if real(found) == real(program) {
		return true
	}
	found = strings.ReplaceAll(found, `\`, "/")
	return found == at || onWindows && strings.EqualFold(found, at)
}
