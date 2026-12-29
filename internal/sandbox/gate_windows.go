package sandbox

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/oknormal/cloudready-outpost/internal/commands"
)

// gated asks about what a program of the agent wants to start, and gives how that starts then. It is written again from what was looked at: the programs take a
// line apart in their own ways, so nothing goes on as the agent wrote it. `gone` closes when the agent stopped the command.
func (o *outside) gated(r *request, gone <-chan struct{}) (program, line string, err error) {
	if r.Name == "taskkill" { // it only reaches other commands
		return "", "", nil
	}
	if r.Name == prefixName {
		return "", "", errors.New("start a shell for this command, such as bash or pwsh")
	}
	program = o.plan.Shells[r.Name]
	if program == "" {
		return "", "", fmt.Errorf("%s doesn't work in the sandbox", r.Name)
	}
	is, line := Command{Folder: r.Cwd, Argv: append([]string{r.Name}, r.Args...)}, joined(append([]string{program}, r.Args...))
	if r.Name == "cmd" { // which reads its line itself
		if text, ok := commands.Prompt(r.Tail); ok {
			is.Argv, line = []string{"cmd", "/c", text}, syscall.EscapeArg(program)+` /d /v:off /s /c "`+text+`"`
		} else { // with a way to read more, which only goes when all is allowed
			is.Argv, line = []string{"cmd"}, syscall.EscapeArg(program)+" "+r.Tail
		}
	}
	for _, e := range r.Env {
		if name, value, _ := strings.Cut(e, "="); strings.EqualFold(name, "GIT_DIR") {
			is.GitFolder = value
		}
	}
	c, err := dialPipe(o.Gate)
	if err != nil {
		return "", "", errors.New("nobody can be asked about this command, so it doesn't run")
	}
	asked := make(chan struct{})
	defer func() {
		close(asked)
		c.Close()
	}()
	go func() {
		select {
		case <-gone:
			c.Close() // the person isn't asked any more
		case <-asked:
		}
	}()
	said, err := question(c, is)
	if err != nil {
		return "", "", err
	}
	if said.Run != "" { // it can have a word in it for one of the other boxes, see run
		r.Tail = said.Run
		program, line = o.text(o.shellFor(r.Name), said.Run)
	}
	return program, line, nil
}

// toTools lets the agent reach the pipes of Outpost with its tools. Only the person can open those, so each gets another one for the box of the agent, whose name
// is in the same file then. See the package bridge.
func (o *outside) toTools(identity string) error {
	folder := filepath.Join(o.dir, "agent")
	files, err := os.ReadDir(folder)
	if err != nil {
		return err
	}
	for _, f := range files {
		file := filepath.Join(folder, f.Name())
		if info, err := f.Info(); err != nil || !info.Mode().IsRegular() || info.Size() > 200 {
			continue
		}
		there, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		if !bytes.HasPrefix(there, []byte(pipeName)) {
			continue
		}
		p, err := newPipe(identity)
		if err != nil {
			return err
		}
		if err := os.WriteFile(file, []byte(p.name), 0o600); err != nil {
			return err
		}
		go p.serve(func(c *os.File, _ syscall.Handle) {
			if tools, err := dialPipe(string(there)); err == nil {
				join(c, tools)
			}
		})
	}
	return nil
}

// changes says whether a file can be made in a folder.
func changes(folder string) bool {
	f, err := os.CreateTemp(folder, ".outpost-")
	if err != nil {
		return false
	}
	f.Close()
	os.Remove(f.Name())
	return true
}
