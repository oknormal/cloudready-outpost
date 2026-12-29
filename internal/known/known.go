// Package known is all that Outpost knows about agents by their names. Nothing else names one, except Claude Code, which has code of its own. An agent that isn't
// in here works too: it only is known less about it.
package known

import (
	"path/filepath"
	"slices"
	"strings"

	"github.com/oknormal/cloudready-outpost/internal/settings"
)

// Agent is one of them.
type Agent struct {
	ID string
	// Programs are the names of its program, and of its package for one that starts with npx or uvx.
	Programs []string
	// Runs are the files and folders of a project that say what it runs, such as tools and plugins. The person's own one does that too, outside of the sandbox, so
	// nobody can change these.
	Runs []string
}

// Agents is the list.
var Agents = []Agent{
	{ID: "opencode", Programs: []string{"opencode", "opencode-ai"},
		Runs: []string{"opencode.json", "opencode.jsonc", ".opencode/opencode.json", ".opencode/opencode.jsonc", ".opencode/plugin", ".opencode/plugins", ".opencode/tool", ".opencode/tools"}},
	{ID: "codex", Programs: []string{"codex", "codex-acp", "@zed-industries/codex-acp"}, Runs: []string{".codex/config.toml", ".codex/hooks.json"}},
	{ID: "gemini", Programs: []string{"gemini", "@google/gemini-cli"}, Runs: []string{".gemini/settings.json", ".gemini/extensions"}},
	{ID: "qwen-code", Programs: []string{"qwen", "@qwen-code/qwen-code"}, Runs: []string{".qwen/settings.json", ".qwen/extensions"}},
	{ID: "cursor", Programs: []string{"cursor-agent"}, Runs: []string{".cursor/mcp.json", ".cursor/hooks.json", ".cursor/cli.json"}},
}

// Of gives what is known about an agent of this computer, or nil. It goes by the command, because the person can call it whatever they want.
func Of(k settings.Kind) *Agent {
	for i, arg := range k.Command {
		name := arg
		if i == 0 {
			name = strings.TrimSuffix(strings.ToLower(filepath.Base(arg)), ".exe")
		} else if at := strings.LastIndex(name, "@"); at > 0 { // a version
			name = name[:at]
		}
		if n := slices.IndexFunc(Agents, func(a Agent) bool { return slices.Contains(a.Programs, name) }); n >= 0 {
			return &Agents[n]
		}
	}
	return nil
}

// Runs are the files that nobody can change in a project because of these agents. An agent that is turned off counts as well: the person has it.
func Runs(all []settings.Kind) []string {
	list := []string{}
	for _, k := range all {
		if a := Of(k); a != nil && !slices.Contains(list, a.Runs[0]) {
			list = append(list, a.Runs...)
		}
	}
	return list
}
