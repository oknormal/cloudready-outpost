package claude

import (
	"encoding/json/v2"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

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
	s := settingsFile{DisableAllHooks: true, DialogExpiry: "never", Permissions: permissions{
		DefaultMode: "default", DisableBypass: "disable", DisableAuto: "disable", BlockReads: boxed, BlockWrites: boxed,
		Allow: []string{}, Ask: []string{"Bash", "PowerShell", "Monitor"}, Deny: []string{"AskUserQuestion"},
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

// arguments writes the files that Claude Code starts with into dir, which commands can't open, and gives its arguments. None of them has the key.
func arguments(job agents.Job, dir, text, resume string, managed bool) ([]string, error) {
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
	if err := os.WriteFile(filepath.Join(dir, "instructions.md"), []byte(text), 0o600); err != nil {
		return nil, err
	}
	args := []string{"-p", "--input-format", "stream-json", "--output-format", "stream-json", "--verbose",
		"--permission-mode", "manual", "--permission-prompt-tool", "stdio",
		// Not those of the person, which can allow more, and not those of the project, which a command could write
		"--setting-sources=", "--settings", filepath.Join(dir, "settings.json"),
		"--strict-mcp-config", "--mcp-config", filepath.Join(dir, "mcp.json"),
		"--append-system-prompt-file", filepath.Join(dir, "instructions.md"),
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
