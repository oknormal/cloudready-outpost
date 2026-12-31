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

// Named is a program by its name alone when that starts the same one. It takes the path of one that runs, without links, as the sandbox tells it. What an agent
// writes can lead elsewhere for it than for Outpost.
func Named(program string) string {
	name := filepath.Base(program)
	if found, err := exec.LookPath(name); err == nil {
		if at, err := filepath.EvalSymlinks(found); err == nil && at == program {
			return name
		}
	}
	return program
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
	found = strings.ReplaceAll(found, `\`, "/")
	return found == at || onWindows && strings.EqualFold(found, at)
}
