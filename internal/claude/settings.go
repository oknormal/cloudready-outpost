package claude

import (
	"encoding/json/v2"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/keep"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
)

const (
	hour  = 3_600_000 // milliseconds
	first = "Listen to my CloudReady"

	// Keep existing unconfigured sessions compatible. These are launch hints only.
	legacyChatEffort   = "medium"
	legacyHelperEffort = "high"
)

// The thinking agent, as in the command for a terminal (packages/web/src/agent/launch.ts in CloudReady).
var thinking = map[string]any{"thinking-agent": map[string]any{
	"description": "Does the analysis that the chat agent of CloudReady hands over, with a task id.",
	"prompt": "You are the thinking agent of CloudReady. Look up all you need with the cloudready tools, think it through, then call reply once, and stop. " +
		"Pass the task id you were given as task in every call, and the chat as chat if you were given one.",
	"model": "opus", "effort": legacyHelperEffort, "background": true,
}}

type settingsFile struct {
	DisableAllHooks bool `json:"disableAllHooks"`
	// With false, Claude Code asks before another model does a message that the safeguards flagged. Without it, it switches by itself.
	SwitchModelsOnFlag bool `json:"switchModelsOnFlag"`
	// How long that question waits. Otherwise Claude Code takes it back after 5 minutes.
	DialogExpiry string      `json:"dialogExpiry"`
	Permissions  permissions `json:"permissions"`
	CleanupDays  int         `json:"cleanupPeriodDays,omitzero"`
	Sandbox      struct {
		Enabled bool `json:"enabled"`
	} `json:"sandbox"`
}

type permissions struct {
	DefaultMode   string   `json:"defaultMode"`
	DisableBypass string   `json:"disableBypassPermissionsMode"`
	DisableAuto   string   `json:"disableAutoMode"`
	BlockReads    bool     `json:"blockReadsOutsideWorkingDirectories"`
	BlockWrites   bool     `json:"blockWritesOutsideWorkingDirectories"`
	Allow         []string `json:"allow"`
	Ask           []string `json:"ask"`
	Deny          []string `json:"deny"`
}

// settingsFor turns what the person chose into settings of Claude Code. Every command comes to Outpost, which mostly answers by itself. What
// isn't in here comes to it as well: see decide.
func settingsFor(job agents.Job) settingsFile {
	boxed := job.Sandbox != protocol.SandboxOff
	s := settingsFile{DisableAllHooks: true, DialogExpiry: "never", CleanupDays: cleanupDays(), Permissions: permissions{
		DefaultMode: "default", DisableBypass: "disable", DisableAuto: "disable", BlockReads: boxed, BlockWrites: boxed,
		Allow: []string{}, Deny: []string{"AskUserQuestion"},
		// It starts subagents without asking, also those for which it makes a branch
		Ask: []string{"Bash", "PowerShell", "Monitor", "Agent(isolation:*)"},
	}}
	// The sandbox of Claude Code stays off: ours takes its place
	if in, ok := below(job.Folder); ok {
		// On other systems, .GIT is .git, and a rule may not know. Outpost answers for each file there. It also does for an agent of someone else, because
		// who runs the computer can take that permission away while the agent works
		if job.Settings.Permissions.Edit == protocol.Allow && runtime.GOOS == "linux" && job.By == "" {
			s.Permissions.Allow = append(s.Permissions.Allow, "Edit("+in+"/**)")
		}
		s.Permissions.Deny = append(s.Permissions.Deny, "Edit("+in+"/**/.git)", "Edit("+in+"/**/.git/**)")
		for _, name := range slices.Concat(keep.Protect, job.Protect) {
			s.Permissions.Deny = append(s.Permissions.Deny, "Edit("+in+"/**/"+name+")")
			if filepath.Ext(name) == "" { // a folder
				s.Permissions.Deny = append(s.Permissions.Deny, "Edit("+in+"/**/"+name+"/**)")
			}
		}
	}
	if job.By != "" { // otherwise it reads in its folder without asking
		s.Permissions.Ask = append(s.Permissions.Ask, "Read", "Glob", "Grep")
	}
	if keep.Internet(job) {
		s.Permissions.Allow = append(s.Permissions.Allow, "WebFetch(domain:*)", "WebSearch")
	} else {
		s.Permissions.Deny = append(s.Permissions.Deny, "WebFetch", "WebSearch")
	}
	return s
}

// cleanupDays is after how many days Claude Code deletes old sessions. It has no number of its own without the settings of the person, and then keeps all of them
// for good. Theirs from terminals are in the same folder, so it has to be their number. It is 0, which deletes nothing, when that can't be read.
func cleanupDays() int {
	home, err := os.UserHomeDir()
	if err != nil {
		return 0
	}
	has := struct {
		Days int `json:"cleanupPeriodDays"`
	}{30} // what it is in Claude Code when they chose none
	data, err := os.ReadFile(filepath.Join(home, ".claude", "settings.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return has.Days
	}
	if err != nil || json.Unmarshal(data, &has) != nil {
		return 0
	}
	return max(has.Days, 0)
}

var isSession = regexp.MustCompile(`^[0-9a-f-]{36}$`)

// stillThere keeps Claude Code from deleting the session of an agent that is here. It goes by when something was last written there, and an agent can wait for a
// message for longer than that. Without its session it couldn't go on after a change of its settings or tools.
func stillThere(session string) {
	home, err := os.UserHomeDir()
	if err != nil || !isSession.MatchString(session) {
		return
	}
	root, err := os.OpenRoot(filepath.Join(home, ".claude", "projects")) // agents can write there, so a link leads nowhere else
	if err != nil {
		return
	}
	defer root.Close()
	files, _ := fs.Glob(root.FS(), "*/"+session+".jsonl")
	for _, file := range files {
		root.Chtimes(file, time.Time{}, time.Now())
	}
}

// below is how the rule for files in a folder begins. It starts with two slashes: with one, it would be the folder of the settings file. For a name that has a
// meaning in a rule there is none, and then Outpost answers for each file.
func below(folder string) (string, bool) {
	folder = filepath.ToSlash(folder)
	if strings.ContainsAny(folder, "*?[]{}()!\\") {
		return "", false
	}
	if drive, rest, ok := strings.Cut(folder, ":"); ok && runtime.GOOS == "windows" {
		folder = "/" + strings.ToLower(drive) + rest
	}
	return "/" + folder, true
}

// tools are those of Claude Code that these agents have. Those that start agents elsewhere, or write to other sessions of the person, aren't in it.
func tools(job agents.Job) string {
	list := []string{"Task", "TaskStop", "ToolSearch", "Bash", "Monitor"}
	if runtime.GOOS == "windows" {
		list = append(list, "PowerShell")
	}
	if job.Settings.Permissions.Edit != protocol.Never {
		list = append(list, "Read", "Glob", "Grep", "Edit", "Write", "NotebookEdit")
	}
	if keep.Internet(job) {
		list = append(list, "WebFetch", "WebSearch")
	}
	return strings.Join(list, ",")
}

// servers are the two that the agent has. The address has the key in it.
func servers(address string) map[string]any {
	return map[string]any{
		"cloudready": map[string]any{"type": "http", "url": address, "timeout": hour, "alwaysLoad": true},
		keep.Own:     map[string]any{"type": "sdk", "name": keep.Own, "alwaysLoad": true},
	}
}

// The files with the instructions of the agent, and with those of the agents that it starts itself. They go once Claude Code has read them.
const forAgent, forItsAgents = "instructions.md", "its-agents.md"

// arguments writes the files that Claude Code starts with into dir, which commands can't open, and gives its arguments. None of them has the key. `its` is the
// text for the agents that it starts itself.
func arguments(job agents.Job, dir, text, its, resume string, managed bool) ([]string, error) {
	has, effort, model, more := servers(job.Address), legacyChatEffort, "", map[string]any(thinking)
	if managed {
		has["cloudready"] = map[string]any{"type": "sdk", "name": "cloudready", "alwaysLoad": true}
	}
	if job.Helps != "" { // it does the work itself, and has no chat
		delete(has, "cloudready")
		effort, more = legacyHelperEffort, map[string]any{}
	} else if job.Policy != nil && (job.Role == "" || job.Role == protocol.ChatRole) {
		provider := job.Kind.ID
		if provider == "" {
			provider = protocol.ClaudeCode
		}
		choice := job.Policy.Choice(provider, protocol.ChatRole)
		if choice.Model != nil && choice.Model.ID != "" {
			model = choice.Model.ID
		}
		if choice.Effort != "" {
			effort = choice.Effort
		}
	}
	agents, err := json.Marshal(more)
	if err != nil {
		return nil, err
	}
	files := map[string]any{"settings.json": settingsFor(job), "mcp.json": map[string]any{"mcpServers": has}}
	for name, content := range files {
		data, err := json.Marshal(content)
		if err != nil {
			return nil, err
		}
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
			return nil, err
		}
	}
	for name, text := range map[string]string{forAgent: text, forItsAgents: its} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			return nil, err
		}
	}
	args := []string{"-p", "--input-format", "stream-json", "--output-format", "stream-json", "--verbose",
		"--permission-mode", "manual", "--permission-prompt-tool", "stdio",
		// Not those of the person, which can allow more, and not those of the project, which a command could write
		"--setting-sources=", "--settings", filepath.Join(dir, "settings.json"),
		"--strict-mcp-config", "--mcp-config", filepath.Join(dir, "mcp.json"),
		"--append-system-prompt-file", filepath.Join(dir, forAgent), "--append-subagent-system-prompt-file", filepath.Join(dir, forItsAgents),
		"--tools", tools(job), "--allowedTools", "mcp__cloudready", "--effort", effort, "--agents", string(agents)}
	if model != "" {
		args = append(args, "--model", model)
	}
	if job.Sandbox != protocol.SandboxOff {
		args = append(args, "--restricted") // keeps its own tools for files in the folders
	}
	if managed {
		args = append(args, "--replay-user-messages")
	}
	if job.Project != job.Folder {
		args = append(args, "--add-dir", job.Folder)
	}
	if resume != "" {
		args = append(args, "--resume", resume)
	}
	return args, nil
}
