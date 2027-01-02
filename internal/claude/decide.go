package claude

import (
	"cmp"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"runtime"
	"strings"

	"github.com/oknormal/cloudready-outpost/internal/keep"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
)

// decide says whether a tool may do that, and gives what it runs with. All that isn't allowed in the settings of Claude Code comes here, and what isn't known
// is refused.
func (s *session) decide(ctx context.Context, tool string, input jsontext.Value) (keep.Verdict, jsontext.Value) {
	switch tool {
	case "Bash", "PowerShell", "Monitor":
		return s.command(ctx, tool, input)
	case "Read", "Glob", "Grep":
		return s.file(ctx, input, false), input
	case "Edit", "Write", "NotebookEdit":
		return s.file(ctx, input, true), input
	case "WebFetch", "WebSearch":
		if keep.Internet(s.Job) {
			return keep.Verdict{Allow: true}, input
		}
		return s.NotAllowed("the internet"), input
	case "Task", "Agent":
		return s.subagent(ctx, input), input
	case "TaskStop", "TaskOutput", "ToolSearch":
		return keep.Verdict{Allow: true}, input
	}
	if strings.HasPrefix(tool, "mcp__cloudready__") {
		return keep.Verdict{Allow: true}, input
	}
	if name, ok := strings.CutPrefix(tool, "mcp__"+keep.Own+"__"); ok {
		return s.AllowTool(ctx, name, input), input
	}
	return keep.No("Agents of Outpost don't have the tool %s.", tool), input
}

func (s *session) command(ctx context.Context, tool string, input jsontext.Value) (keep.Verdict, jsontext.Value) {
	var fields map[string]jsontext.Value
	var command string
	if err := json.Unmarshal(input, &fields); err != nil || json.Unmarshal(fields["command"], &command) != nil {
		return keep.No("There is no command in it."), input
	}
	shell := keep.Bash
	switch {
	case tool == "PowerShell":
		shell = keep.PowerShell
	case tool == "Monitor" && runtime.GOOS == "windows": // Which one it takes there depends on what is installed
		shell = keep.Either
	}
	v := s.Command(ctx, shell, command, tool == "Monitor")
	if !v.Allow || v.Run == "" {
		return v, input
	}
	// Another text runs in place of the command
	var err error
	if fields["command"], err = json.Marshal(v.Run); err == nil {
		input, err = json.Marshal(fields)
	}
	if err != nil {
		return keep.No("This command can't be passed on."), input
	}
	return v, input
}

// subagent is for one that is started. In a worktree of its own, Claude Code makes that and its branch by itself, so no command for it comes here. Another
// isolation would take the project to another computer.
func (s *session) subagent(ctx context.Context, input jsontext.Value) keep.Verdict {
	var in struct {
		Isolation   string `json:"isolation"`
		Description string `json:"description"`
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return keep.No("It isn't clear how this agent would run.")
	}
	switch in.Isolation {
	case "":
		return keep.Verdict{Allow: true}
	case "worktree":
		return s.Permitted(ctx, protocol.AskedCommit, strings.TrimSpace("A branch and a worktree for a subagent: "+in.Description), s.Project.Now(),
			protocol.Why{Permission: protocol.AskedCommit})
	}
	return keep.No("Agents of Outpost can't start others with the isolation %s. Start it without one.", in.Isolation)
}

// file is for the tools of the agent that open files. On Linux, those of the runner's agents in the folder mostly don't come here: the settings allow them.
func (s *session) file(ctx context.Context, input jsontext.Value, change bool) keep.Verdict {
	var in struct {
		File     string `json:"file_path"`
		Notebook string `json:"notebook_path"`
		Path     string `json:"path"`
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return keep.No("It isn't clear which file this is about.")
	}
	path := cmp.Or(in.File, in.Notebook, in.Path)
	if path == "" && !change {
		path = s.Job.Project // where a search starts
	}
	return s.File(ctx, path, change)
}
