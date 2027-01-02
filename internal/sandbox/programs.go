package sandbox

import (
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/oknormal/cloudready-outpost/internal/paths"
)

// Folders in the home folder that only have programs in them, and files that say which version of one counts.
var knownPrograms = []string{".nvm/versions", ".rustup", ".pyenv", ".rbenv", ".asdf", ".tool-versions", ".volta/bin", ".volta/tools", ".volta/layout.v4", ".sdkman/candidates", ".bun/bin", ".deno/bin",
	".local/share/uv/python", ".local/share/uv/tools", ".local/share/mise/installs", ".local/share/pipx/venvs", ".local/pipx/venvs",
	".cache/ms-playwright", "Library/Caches/ms-playwright",
	"AppData/Local/Programs", "AppData/Local/ms-playwright", "AppData/Local/Microsoft/WinGet/Packages", "AppData/Roaming/npm", "AppData/Roaming/nvm", "scoop/apps"}

// Programs finds the programs that the person has in the home folder, from PATH and the folders that are known, for Config.Programs.
// It opens as little as it can: ~/.cargo has a login beside its programs, and ~/.local has all kinds of data.
func Programs() (found []string) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil
	}
	if home, err = filepath.EvalSymlinks(home); err != nil {
		return nil
	}
	add := func(p string) {
		if p != home && paths.Inside(home, p) && !slices.Contains(found, p) {
			if _, err := os.Stat(p); err == nil {
				found = append(found, p)
			}
		}
	}
	for _, k := range knownPrograms {
		add(filepath.Join(home, k))
	}
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		dir, err := filepath.EvalSymlinks(dir)
		if err != nil || !filepath.IsAbs(dir) || !paths.Inside(home, dir) || dir == home {
			continue
		}
		add(installation(dir, home))
		entries, _ := os.ReadDir(dir)
		for _, e := range entries {
			// Such as ~/.local/bin/claude, which is a link to ~/.local/share/claude/versions/2.1.356
			if p, err := filepath.EvalSymlinks(filepath.Join(dir, e.Name())); err == nil && !paths.Inside(dir, p) {
				if whole := installation(filepath.Dir(p), home); whole != filepath.Dir(p) {
					add(whole)
				} else {
					add(p)
				}
			}
		}
	}
	// What is in another one is open already
	return slices.DeleteFunc(slices.Clone(found), func(p string) bool {
		return slices.ContainsFunc(found, func(o string) bool { return o != p && paths.Inside(o, p) })
	})
}

// installation is the folder above bin when that is one program with its parts, such as Go or Node.js.
func installation(dir, home string) string {
	up := filepath.Dir(dir)
	if filepath.Base(dir) != "bin" || strings.HasPrefix(filepath.Base(up), ".") {
		return dir
	}
	// The source of a program, with all that is beside it. ~/.pyenv is a repository too, but the versions in it are programs
	for at := up; at != home && paths.Inside(home, at) && !strings.HasPrefix(filepath.Base(at), "."); at = filepath.Dir(at) {
		if exists(filepath.Join(at, ".git")) {
			return dir
		}
	}
	beside, _ := os.ReadDir(up)
	if slices.ContainsFunc(beside, func(e os.DirEntry) bool { return exists(filepath.Join(up, e.Name(), ".git")) }) {
		return dir // A folder with projects, such as ~/work with a bin and a lib
	}
	for _, part := range []string{"lib", "pkg/tool", "jre", "jmods"} {
		if _, err := os.Stat(filepath.Join(up, part)); err == nil {
			return up
		}
	}
	return dir
}

// Program gives how one program is started in the box, and what has to be open for that besides Programs: `real` is its file without links. It is for one that
// this knows nothing about, so it goes by what is there: the package that the file is in, and what a script says that it is run with.
func Program(path string) (start, real string, open []string, err error) {
	if real, err = filepath.EvalSymlinks(path); err != nil {
		return "", "", nil, err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", "", nil, err
	}
	if home, err = filepath.EvalSymlinks(home); err != nil {
		return "", "", nil, err
	}
	add := func(file string) {
		if whole := packageOf(file, home); whole != "" && !slices.Contains(open, whole) {
			open = append(open, whole)
		}
	}
	add(real)
	by := interpreter(real)
	for next, links := by, 0; next != "" && paths.Inside(home, next) && links < 40; links++ { // each link on the way has to be there
		add(next)
		to, err := os.Readlink(next)
		if err != nil {
			break
		}
		if !filepath.IsAbs(to) {
			to = filepath.Join(filepath.Dir(next), to)
		}
		next = to
	}
	if by == "" && filepath.Base(real) != filepath.Base(path) { // some do what the name says that they are started by
		return path, real, append(open, path), nil
	}
	return real, real, open, nil
}

// packageOf is the folder that a file needs to run, when it is in one: all of its node_modules, its package, or the installation that its bin is in.
func packageOf(file, home string) string {
	if !paths.Inside(home, file) {
		return ""
	}
	for dir := filepath.Dir(file); dir != home && paths.Inside(home, dir); dir = filepath.Dir(dir) {
		if before, _, ok := strings.Cut(filepath.ToSlash(dir)+"/", "/node_modules/"); ok && paths.Inside(home, before) {
			return filepath.Join(before, "node_modules")
		}
		for _, sign := range []string{"package.json", "pyvenv.cfg"} {
			if _, err := os.Stat(filepath.Join(dir, sign)); err == nil {
				return dir
			}
		}
	}
	if whole := installation(filepath.Dir(file), home); whole != filepath.Dir(file) && whole != home {
		return whole
	}
	return file
}

// interpreter is the program that runs a script, when its first line has the path of one.
func interpreter(script string) string {
	if words := startedBy(script); len(words) > 0 && filepath.IsAbs(words[0]) {
		return words[0]
	}
	return ""
}

// startedBy is what a script says that it is run with, as words.
func startedBy(script string) []string {
	file, err := os.Open(script)
	if err != nil {
		return nil
	}
	defer file.Close()
	data := make([]byte, 512)
	n, _ := io.ReadFull(file, data)
	line, _, _ := strings.Cut(string(data[:n]), "\n")
	line, ok := strings.CutPrefix(line, "#!")
	if !ok {
		return nil
	}
	return strings.Fields(line)
}

// Shell is the shell that a program is a script for, such as "bash", or empty.
func Shell(path string) string {
	for _, word := range startedBy(path) { // also "/usr/bin/env -S bash -e"
		if name := filepath.Base(word); slices.Contains([]string{"sh", "bash", "dash", "zsh", "ksh", "fish"}, name) {
			return name
		} else if name != "env" && !strings.HasPrefix(word, "-") {
			return ""
		}
	}
	return ""
}
