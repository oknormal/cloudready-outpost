package keep

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"unicode"

	"github.com/oknormal/cloudready-outpost/internal/paths"
	"github.com/oknormal/cloudready-outpost/internal/repositories"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

// Project is the one that an agent works in now. It is the same after the agent was started again. It is only what a tool takes when nothing else is
// said, and what the person sees: the agent can open all of its folder anyway, and without the sandbox all that the person can.
type Project struct {
	mu   sync.Mutex
	path string
}

// NewProject is one that starts in this folder.
func NewProject(path string) *Project { return &Project{path: path} }

// Now is where it works.
func (p *Project) Now() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.path
}

var projectTool = func() tool {
	t := tool{Name: "project", Description: "Says which project you work in, and gives its instructions. Call it before you work in another project than the one you are in. " +
		"The other tools use this one when you give no folder, and the next agent for this product starts there when it is in your folder. It doesn't change the folder of your commands."}
	t.Input.Type, t.Input.Required = "object", []string{"folder"}
	t.Input.Properties = map[string]property{"folder": {Type: "string", Description: "Full path of the project, such as the folder with its repository."}}
	return t
}()

// wantedProject gives the folder without links.
func (a *Agent) wantedProject(input jsontext.Value) (string, error) {
	var w struct {
		Folder string `json:"folder"`
	}
	if err := json.Unmarshal(input, &w, json.RejectUnknownMembers(true)); err != nil || !filepath.IsAbs(w.Folder) {
		return "", errors.New("this tool takes the full path of a folder, and nothing else")
	}
	return a.openFolder(w.Folder)
}

// openFolder gives a folder that the agent can work in, without links.
func (a *Agent) openFolder(folder string) (string, error) {
	if !filepath.IsAbs(folder) {
		return "", errors.New("this isn't the full path of a folder")
	}
	path := Resolved(filepath.Clean(folder))
	inside := paths.Inside(a.Job.Folder, path)
	if !inside && !a.Job.Anywhere() {
		return "", fmt.Errorf("this is outside of your folder, %s", a.Job.Folder)
	}
	if !IsFolder(path) {
		return "", errors.New("there is no such folder")
	}
	if !inside && repositories.In(path, Resolved(a.Keeper.Store.Folder)) {
		return "", errors.New("the settings of Outpost are closed for agents")
	}
	if !inside && !a.Keeper.mine(path) { // its instructions are told to the agent as those of the person
		return "", errors.New("this folder belongs to another user of this computer")
	}
	return path, nil
}

func (a *Agent) goTo(input jsontext.Value) (string, error) {
	path, err := a.wantedProject(input)
	if err != nil {
		return "", err
	}
	a.Project.mu.Lock()
	a.Project.path = path
	a.Project.mu.Unlock()
	a.Host.Log("It works in %s now", settings.Show(path))
	if err := a.Host.Project(path); err != nil {
		a.Host.Log("The project couldn't be remembered for the next agent: %v", err)
	}
	text := a.OfProject(path)
	if text == "" {
		text = "It has no instructions for agents."
	}
	if !paths.Inside(a.Job.Folder, path) {
		text = fmt.Sprintf("It is outside of the folder of this product, so the next agent doesn't start there.\n\n%s", text)
	}
	return fmt.Sprintf("You are in the project %s now.\n\n%s", path, text), nil
}

// mostListed is how many repositories an agent is told about. It can find the others by itself.
const mostListed = 100

// listed gives the repositories for the instructions, without worktrees and submodules, and how many are left out.
func listed(found repositories.Found) (list []string, more string) {
	left := 0
	for _, p := range found.Places {
		if p.Broken != nil || p.Common != filepath.Join(p.Path, ".git") && paths.Inside(found.Folder, p.Common) {
			continue
		}
		if len(list) == mostListed {
			left++
			continue
		}
		path := p.Path
		if strings.ContainsFunc(path, func(r rune) bool { return !unicode.IsPrint(r) }) { // so that a name can't look like a line of the instructions
			path = strconv.Quote(path)
		}
		list = append(list, path)
	}
	if left > 0 {
		more = fmt.Sprintf(", and %d more", left)
	}
	return list, more
}

// largest is how much of a file with instructions is taken.
const largest = 100_000

// OfProject gives the instructions of a project, also of one outside of the folder for an agent that works anywhere.
func (a *Agent) OfProject(path string) string {
	if a.Job.Anywhere() && !paths.Inside(a.Job.Folder, path) {
		return InstructionsOf(path, path)
	}
	return InstructionsOf(a.Job.Folder, path)
}

// InstructionsOf gives the instructions of a project, because Claude Code doesn't read them without the settings of the project. This is outside of the
// sandbox, so a link that leads out of the project isn't followed, and neither is one that takes the place of a folder on the way to it.
func InstructionsOf(folder, path string) string {
	rel, err := filepath.Rel(folder, path)
	if err != nil {
		return ""
	}
	all, err := os.OpenRoot(folder)
	if err != nil {
		return ""
	}
	defer all.Close()
	root, err := all.OpenRoot(rel)
	if err != nil {
		return ""
	}
	defer root.Close()
	var texts []string
	for _, name := range []string{"CLAUDE.md", ".claude/CLAUDE.md", "CLAUDE.local.md", "AGENTS.md"} {
		if name == "AGENTS.md" && len(texts) > 0 {
			continue
		}
		if text := read(root, name); text != "" {
			texts = append(texts, fmt.Sprintf("## %s\n\n%s", filepath.Join(path, name), text))
		}
	}
	if len(texts) > 0 {
		texts = append([]string{"# Instructions of the project\n\nA line with @ and a path names another file that belongs to them. Read it when it matters."}, texts...)
	}
	if info, err := root.Stat(".claude/skills"); err == nil && info.IsDir() {
		texts = append(texts, "The project has skills in .claude/skills, which aren't loaded. When a task sounds like one of them, read its SKILL.md.")
	}
	if info, err := root.Stat(".claude/rules"); err == nil && info.IsDir() {
		texts = append(texts, "The project has rules in .claude/rules, which aren't loaded. Read those without `paths:` at their top before you start, and the others when you work on a file that they name.")
	}
	return strings.Join(texts, "\n\n")
}

func read(root *os.Root, name string) string {
	// Looked at first, because opening a pipe would wait for ever
	if info, err := root.Stat(name); err != nil || !info.Mode().IsRegular() {
		return ""
	}
	file, err := root.OpenFile(name, os.O_RDONLY|nonblock, 0)
	if err != nil {
		return ""
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, largest+1))
	if err != nil {
		return ""
	}
	more := ""
	if len(data) > largest {
		data, more = data[:largest], "\n\n(This file goes on. It is too long to have all of it here, so read the rest in it.)"
	}
	return strings.TrimSpace(strings.ToValidUTF8(string(data), "")) + more
}
