// Package known is all that Outpost knows about agents by their names. Nothing else names one, except Claude Code, which has code of its own. An agent that isn't
// in here works too: it only is known less about it.
//
// The names and commands are from the public registry of the Agent Client Protocol, https://agentclientprotocol.com/registry, as of December 2026. Those that only
// its packages can start (npx, uvx) and that install no program are left out: Outpost downloads nothing.
package known

import (
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

// Agent is one of them.
type Agent struct {
	ID, Name string
	// Programs are the names of its program. Packages are those that npx or uvx can start it from.
	Programs, Packages []string
	// Way is how Outpost talks to it, when that isn't over ACP.
	Way settings.Way
	// Args make it speak ACP, or what its Way is.
	Args []string
	// Login is what it needs from the home folder on Linux: its login, and what it keeps. ReadOnly is what in there its person's own one runs or takes as
	// instructions, see keep.Program. Without a Login, the person says where it is.
	Login, ReadOnly []string
	// Hidden are folders in its Login with which it would reach what runs outside of the sandbox, such as another one of it.
	Hidden []string
	// LogIn is the command for that in a terminal.
	LogIn string
	// Env is what it is started with. Asks is more of that, which makes it ask before edits and commands, for when not everything is allowed.
	Env, Asks []string
	// Runs are the files and folders of a project that say what it runs, such as tools and plugins. The person's own one does that too, outside of the sandbox, so
	// nobody can change these.
	Runs []string
	// Unasked are files of the person with which it runs commands without a question, and Outpost can't turn that off. Only the sandbox holds it then. They are
	// patterns, in the home folder or with a full path.
	Unasked []string
	// Websites are what it needs itself: its model and its login.
	Websites []string
}

// openCodeAsks counts for each of its own modes, because a file of the project or of the person could allow all in one of them. The questions of an agent that it
// starts itself don't come over ACP in version 1, and it would wait forever, so it starts none then.
const openCodeAsks = `{"edit":"ask","bash":"ask","external_directory":"ask","task":"deny"}`

// codexReads is what the person's own Codex runs or takes as instructions, and codexRuns the same in a project. In codexRules is which commands it doesn't ask about.
var (
	codexReads = []string{".codex/config.toml", ".codex/AGENTS.md", ".codex/AGENTS.override.md", ".codex/hooks.json", ".codex/hooks", ".codex/rules", ".codex/skills", ".codex/agents",
		".codex/prompts", ".codex/plugins", ".codex/memories", ".codex/memories_v2", ".codex/memories_extensions", ".codex/packages", ".codex/vendor_imports", ".codex/worktrees"}
	codexHides = []string{".codex/app-server-control", ".codex/app-server-daemon", ".codex/ipc"}
	codexRuns  = []string{".codex/config.toml", ".codex/hooks.json", ".codex/hooks", ".codex/rules"}
	codexRules = []string{".codex/rules/*.rules", "/etc/codex/rules/*.rules"}
	codexSites = []string{"chatgpt.com", "api.openai.com", "auth.openai.com"}
	// Tight allowlists for Google OAuth sign-in, token refresh, userinfo, and Cloud Code / Gemini inference.
	antigravitySites = []string{"oauth2.googleapis.com", "www.googleapis.com", "accounts.google.com", "daily-cloudcode-pa.googleapis.com", "cloudcode-pa.googleapis.com", "generativelanguage.googleapis.com"}
	geminiSites      = []string{"oauth2.googleapis.com", "www.googleapis.com", "accounts.google.com", "cloudcode-pa.googleapis.com", "generativelanguage.googleapis.com"}
)

// Agents is the list.
var Agents = []Agent{
	{ID: "opencode", Name: "OpenCode", Programs: []string{"opencode"}, Packages: []string{"opencode-ai"}, Args: []string{"acp"},
		Login:    []string{".local/share/opencode", ".local/state/opencode"},
		ReadOnly: []string{".config/opencode/*", ".cache/opencode/*", ".local/share/opencode/bin"}, LogIn: "opencode auth login",
		Env: []string{"OPENCODE_DISABLE_AUTOUPDATE=1"},
		Asks: []string{`OPENCODE_CONFIG_CONTENT={"permission":` + openCodeAsks + `,"default_agent":"build","agent":{"build":{"permission":` + openCodeAsks +
			`},"plan":{"permission":` + openCodeAsks + `}}}`},
		Runs: []string{"opencode.json", "opencode.jsonc", ".opencode/opencode.json", ".opencode/opencode.jsonc", ".opencode/plugin", ".opencode/plugins", ".opencode/tool", ".opencode/tools"}},
	{ID: "codex", Name: "Codex", Programs: []string{"codex"}, Packages: []string{"@openai/codex"}, Way: settings.WayCodex, Args: []string{"app-server"},
		Login: []string{".codex"}, ReadOnly: codexReads, Hidden: codexHides, LogIn: "codex login --device-auth",
		Runs: codexRuns, Unasked: codexRules, Websites: codexSites},
	{ID: "codex-acp", Name: "Codex over ACP", Programs: []string{"codex-acp"}, Packages: []string{"@agentclientprotocol/codex-acp", "@zed-industries/codex-acp"},
		Login: []string{".codex"}, ReadOnly: codexReads, Hidden: codexHides, LogIn: "codex login --device-auth",
		Runs: codexRuns, Unasked: codexRules, Websites: codexSites},
	// Only Antigravity's own state is visible. No shared Gemini CLI login
	// or host keyring is exposed to the agent.
	{ID: "antigravity", Name: "Antigravity CLI", Programs: []string{"agy"}, Way: settings.WayACP, Args: []string{"acp"},
		Login: []string{".gemini/antigravity-cli"}, ReadOnly: []string{".gemini/antigravity-cli/settings.json", ".gemini/antigravity-cli/keybindings.json", ".gemini/antigravity-cli/skills", ".gemini/antigravity-cli/mcp_config.json", ".gemini/antigravity-cli/hooks", ".gemini/antigravity-cli/extensions"}, LogIn: "agy acp --login",
		Runs: []string{".agents", ".agent", "_agents", "_agent", ".gemini/settings.json", ".gemini/extensions"}, Websites: antigravitySites},
	{ID: "gemini", Name: "Gemini CLI", Programs: []string{"gemini"}, Packages: []string{"@google/gemini-cli"}, Args: []string{"--acp"},
		Login: []string{".gemini"}, ReadOnly: []string{".gemini/settings.json", ".gemini/extensions", ".gemini/GEMINI.md", ".gemini/commands", ".gemini/skills", ".gemini/policies"}, LogIn: "NO_BROWSER=true gemini",
		Runs: []string{".gemini/settings.json", ".gemini/extensions"}, Websites: geminiSites},
	{ID: "qwen-code", Name: "Qwen Code", Programs: []string{"qwen"}, Packages: []string{"@qwen-code/qwen-code"}, Args: []string{"--acp"},
		Login: []string{".qwen"}, ReadOnly: []string{".qwen/settings.json", ".qwen/extensions", ".qwen/QWEN.md", ".qwen/commands", ".qwen/skills"}, LogIn: "qwen",
		Runs: []string{".qwen/settings.json", ".qwen/extensions"}},
	{ID: "goose", Name: "Goose", Programs: []string{"goose"}, Args: []string{"acp"},
		Login: []string{".local/share/goose", ".local/state/goose"}, ReadOnly: []string{".config/goose/*"}, LogIn: "goose configure"},
	{ID: "cursor", Name: "Cursor", Programs: []string{"cursor-agent"}, Args: []string{"acp"}, LogIn: "cursor-agent login",
		Runs: []string{".cursor/mcp.json", ".cursor/hooks.json", ".cursor/cli.json"}},
	{ID: "github-copilot-cli", Name: "GitHub Copilot", Programs: []string{"copilot"}, Packages: []string{"@github/copilot"}, Args: []string{"--acp"}, LogIn: "copilot login"},
	{ID: "auggie", Name: "Auggie", Programs: []string{"auggie"}, Packages: []string{"@augmentcode/auggie"}, Args: []string{"--acp"}, LogIn: "auggie auth login --headless", Env: []string{"AUGMENT_DISABLE_AUTO_UPDATE=1"}},
	{ID: "cline", Name: "Cline", Programs: []string{"cline"}, Packages: []string{"cline"}, Args: []string{"--acp"}, LogIn: "cline auth"},
	{ID: "kiro", Name: "Kiro CLI", Programs: []string{"kiro-cli"}, Args: []string{"acp"}, LogIn: "kiro-cli login --use-device-flow"},
	{ID: "factory-droid", Name: "Factory Droid", Programs: []string{"droid"}, Packages: []string{"droid"}, Args: []string{"exec", "--output-format", "acp-daemon"},
		Env: []string{"DROID_DISABLE_AUTO_UPDATE=true", "FACTORY_DROID_AUTO_UPDATE_ENABLED=false"}},
	{ID: "amp-acp", Name: "Amp", Programs: []string{"amp-acp"}},
	{ID: "bob", Name: "Bob", Programs: []string{"bob"}, Packages: []string{"@ibm/bob"}, Args: []string{"acp"}},
	{ID: "codebuddy-code", Name: "CodeBuddy", Programs: []string{"codebuddy"}, Packages: []string{"@tencent-ai/codebuddy-code"}, Args: []string{"--acp"}},
	{ID: "devin", Name: "Devin", Programs: []string{"devin"}, Args: []string{"acp"}},
	{ID: "dirac", Name: "Dirac", Programs: []string{"dirac"}, Packages: []string{"dirac-cli"}, Args: []string{"--acp"}},
	{ID: "grok-build", Name: "Grok Build", Programs: []string{"grok"}, Packages: []string{"@xai-official/grok"}, Args: []string{"agent", "stdio"}},
	{ID: "junie", Name: "Junie", Programs: []string{"junie"}, Args: []string{"--acp=true"}},
	{ID: "kilo", Name: "Kilo", Programs: []string{"kilo", "kilocode"}, Packages: []string{"@kilocode/cli"}, Args: []string{"acp"}},
	{ID: "kimi-code", Name: "Kimi Code", Programs: []string{"kimi"}, Packages: []string{"@moonshot-ai/kimi-code"}, Args: []string{"acp"}},
	{ID: "mistral-vibe", Name: "Mistral Vibe", Programs: []string{"vibe-acp"}},
	{ID: "qoder", Name: "Qoder CLI", Programs: []string{"qodercli"}, Packages: []string{"@qoder-ai/qodercli"}, Args: []string{"--acp"}},
	{ID: "stakpak", Name: "Stakpak", Programs: []string{"stakpak"}, Args: []string{"acp"}},
	{ID: "vtcode", Name: "VT Code", Programs: []string{"vtcode"}, Args: []string{"acp"}, Env: []string{"VT_ACP_ENABLED=1", "VT_ACP_ZED_ENABLED=1"}},
}

// Discovery notices are only for a recognized Gemini CLI command.
const GeminiDesktopNotice = "Gemini CLI (gemini) is legacy. We recommend using Antigravity CLI (agy) for a better experience"
const GeminiTerminalNotice = "Upgrade to Antigravity CLI - Gemini CLI is deprecated and not well supported"

// Of gives what is known about an agent of this computer, or nil. It goes by the command, because the person can call it whatever they want.
func Of(k settings.Kind) *Agent {
	for i, arg := range k.Command {
		n := slices.IndexFunc(Agents, func(a Agent) bool {
			if i == 0 {
				return slices.Contains(a.Programs, bare(arg))
			}
			name := arg
			if at := strings.LastIndex(name, "@"); at > 0 { // a version
				name = name[:at]
			}
			return slices.Contains([]string{"npx", "npm", "bunx", "pnpm", "uvx"}, bare(k.Command[0])) && slices.Contains(a.Packages, name)
		})
		if n >= 0 {
			return &Agents[n]
		}
	}
	return nil
}

// bare is the name of a program without its folder and, on Windows, what is behind it.
func bare(path string) string {
	name := filepath.Base(path)
	for _, end := range []string{".exe", ".cmd", ".bat"} {
		if cut, ok := strings.CutSuffix(strings.ToLower(name), end); ok {
			return cut
		}
	}
	return name
}

// Runs are the files that nobody can change in a project because of these agents. An agent that is turned off counts as well: the person has it.
func Runs(all []settings.Kind) []string {
	list := []string{}
	for _, k := range all {
		if a := Of(k); a != nil && len(a.Runs) > 0 && !slices.Contains(list, a.Runs[0]) {
			list = append(list, a.Runs...)
		}
	}
	return list
}

// Environment is what an agent is started with. `asks` says that it has to ask, because not everything is allowed.
func Environment(k settings.Kind, asks bool) []string {
	a := Of(k)
	if a == nil {
		return nil
	}
	if asks {
		return slices.Concat(a.Env, a.Asks)
	}
	return a.Env
}

// Find looks which of them are installed, and starts none. The commands are what each would be added with. Those that the computer has already are left out.
func Find(has []settings.Kind) (found []settings.Kind) {
	for _, a := range Agents {
		if slices.ContainsFunc(has, func(k settings.Kind) bool { is := Of(k); return k.ID == a.ID || is != nil && is.ID == a.ID }) {
			continue
		}
		for _, name := range a.Programs {
			if program := where(name); program != "" {
				found = append(found, settings.Kind{ID: a.ID, Name: a.Name, Way: cmp.Or(a.Way, settings.WayACP), Command: append([]string{program}, a.Args...), Login: []string{}, Can: settings.Untried()})
				break
			}
		}
	}
	return found
}

// Program resolves a command for a check or launch. Built-in names also get the
// installation-folder fallback when Outpost's PATH is shorter than a terminal's.
// Explicit paths and custom program names retain their usual meaning.
func Program(name string) (string, error) {
	if settings.ProgramName(name) && slices.ContainsFunc(Agents, func(a Agent) bool { return slices.Contains(a.Programs, bare(name)) }) {
		if found := where(name); found != "" {
			name = found
		}
	}
	// nvm has the programs of each version of Node in a folder of its own, which goes with that version
	if folder := filepath.Dir(name); strings.Contains(filepath.ToSlash(folder), "/"+ofNvm+"/") {
		if _, err := os.Stat(name); errors.Is(err, fs.ErrNotExist) {
			name = cmp.Or(where(filepath.Base(name)), name)
		}
	}
	return settings.Program(name, "")
}

const ofNvm = ".nvm/versions/node"

// numbers are those of a version, such as v22.20.0 in the path of a program.
func numbers(path string) (all []int) {
	version, _, _ := strings.Cut(path[strings.LastIndex(path, ofNvm)+len(ofNvm)+1:], "/")
	for part := range strings.SplitSeq(strings.TrimPrefix(version, "v"), ".") {
		n, _ := strconv.Atoi(part)
		all = append(all, n)
	}
	return all
}

// where prefers the command name on PATH, and otherwise gives its full path. A service can have a shorter PATH than a terminal, so it also looks where installers put theirs.
func where(name string) string {
	if path, err := exec.LookPath(name); err == nil && !another(name, filepath.Dir(path)) {
		return name
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	if runtime.GOOS == "windows" {
		return whereOnWindows(name, home)
	}
	places := []string{".local/bin", "." + name + "/bin", ".bun/bin", ".npm-global/bin", ".cargo/bin", "go/bin", ".local/share/pnpm", ".volta/bin"}
	for i := range places {
		places[i] = filepath.Join(home, places[i])
	}
	places = append(places, "/usr/local/bin", "/opt/homebrew/bin", "/snap/bin", "/home/linuxbrew/.linuxbrew/bin")
	nodes, _ := filepath.Glob(filepath.Join(home, ofNvm, "*/bin"))
	slices.SortFunc(nodes, func(a, b string) int { return slices.Compare(numbers(b), numbers(a)) }) // the newest first
	for _, folder := range append(places, nodes...) {
		path := filepath.Join(folder, name)
		if info, err := os.Stat(path); err == nil && !another(name, folder) && info.Mode().IsRegular() && info.Mode().Perm()&0o111 != 0 {
			return path
		}
	}
	return ""
}

// another says that a program in this folder isn't the agent with its name: go puts goose for databases there, and cargo bob for the versions of Neovim.
func another(name, folder string) bool {
	from := map[string]string{"goose": "go/bin", "bob": ".cargo/bin"}[name]
	return from != "" && strings.HasSuffix(filepath.ToSlash(folder), "/"+from)
}

func whereOnWindows(name, home string) string {
	places := []string{filepath.Join(home, ".local", "bin"), filepath.Join(home, "."+name, "bin"), filepath.Join(home, ".bun", "bin"), filepath.Join(home, ".cargo", "bin"),
		filepath.Join(home, "go", "bin"), filepath.Join(home, "scoop", "shims")}
	if roaming := os.Getenv("APPDATA"); roaming != "" {
		places = append(places, filepath.Join(roaming, "npm"))
	}
	if local := os.Getenv("LOCALAPPDATA"); local != "" {
		places = append(places, filepath.Join(local, "pnpm"), filepath.Join(local, "Volta", "bin"), filepath.Join(local, "Microsoft", "WinGet", "Links"), filepath.Join(local, "Programs", name))
	}
	for _, folder := range places {
		for _, end := range []string{".exe", ".cmd"} {
			path := filepath.Join(folder, name+end)
			if info, err := os.Stat(path); err == nil && !another(name, folder) && info.Mode().IsRegular() {
				return path
			}
		}
	}
	return ""
}

// Files are what an agent gets from the home folder in the sandbox, as paths in there: what its person named, or else what is known. ReadOnly are those that it
// can't change.
func Files(k settings.Kind) (login, readOnly []string) {
	a := Of(k)
	if len(k.Login) > 0 || a == nil {
		home, _ := os.UserHomeDir()
		for _, path := range k.Login {
			if rel, err := filepath.Rel(home, path); err == nil {
				login = append(login, rel)
			}
		}
	} else {
		login = a.Login
	}
	if a != nil {
		readOnly = a.ReadOnly
	}
	return login, readOnly
}

// Hidden are the folders of Agent.Hidden, and Websites those of Agent.Websites with what the person allowed for it.
func Hidden(k settings.Kind) []string {
	if a := Of(k); a != nil {
		return a.Hidden
	}
	return nil
}

func Websites(k settings.Kind) []string {
	if a := Of(k); a != nil {
		return slices.Concat(a.Websites, k.Websites)
	}
	return k.Websites
}

// Unasked gives the files that let this agent run commands without a question. See Agent.Unasked.
func Unasked(k settings.Kind) (files []string) {
	a := Of(k)
	home, err := os.UserHomeDir()
	if a == nil || err != nil {
		return nil
	}
	for _, pattern := range a.Unasked {
		if rest, ok := strings.CutPrefix(pattern, "/etc/codex/"); ok && runtime.GOOS == "windows" {
			pattern = filepath.Join(os.Getenv("ProgramData"), "OpenAI", "Codex", rest)
		} else if !filepath.IsAbs(pattern) {
			pattern = filepath.Join(home, pattern)
		}
		found, _ := filepath.Glob(pattern)
		files = append(files, found...)
	}
	return files
}

// Typed is an agent that the person described with a command. One that Outpost talks to in a way of its own is started as that needs it. It is an error when it
// would get the login of another one.
func Typed(k settings.Kind) (settings.Kind, error) {
	is := Of(k)
	home, _ := os.UserHomeDir()
	if real, err := filepath.EvalSymlinks(home); err == nil {
		home = real
	}
	for _, login := range k.Login {
		for _, a := range Agents {
			for _, path := range slices.Concat(a.Login, a.ReadOnly) {
				at := filepath.Join(home, strings.TrimSuffix(path, "/*"))
				if (inside(login, at) || inside(at, login)) && (is == nil || !slices.Contains(is.Login, path) && !slices.Contains(is.ReadOnly, path)) {
					return k, fmt.Errorf("the login of %s is in %s, and only %s gets that. Choose the folder of this agent alone, or name the program %q", a.Name, settings.Show(at), a.Name, a.Programs[0])
				}
			}
		}
	}
	if a := is; a != nil && k.Way != settings.WayReplies && a.Way != "" && slices.Contains(a.Programs, bare(k.Command[0])) {
		if len(k.Command) == 1 {
			k.Way, k.Command = a.Way, append(k.Command[:1:1], a.Args...)
		} else if len(k.Command) > len(a.Args) && slices.Equal(k.Command[1:1+len(a.Args)], a.Args) {
			k.Way = a.Way
		}
	}
	return k, nil
}

func inside(folder, path string) bool {
	rel, err := filepath.Rel(folder, path)
	return err == nil && filepath.IsLocal(rel)
}

// Speaks says that Outpost knows how this program is talked to with exactly this command. Then nothing else has to be tried.
func Speaks(k settings.Kind) bool {
	a := Of(k)
	return a != nil && len(k.Command) > 0 && slices.Contains(a.Programs, bare(k.Command[0])) && slices.Equal(k.Command[1:], a.Args)
}

// Stamp is another text when something in the login of an agent changed, such as after somebody logged in. It opens no file.
func Stamp(k settings.Kind) string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	count, last := 0, int64(0)
	look := func(info os.FileInfo, err error) {
		if err == nil {
			count, last = count+1, max(last, info.ModTime().UnixNano())
		}
	}
	login, _ := Files(k)
	for _, path := range login {
		look(os.Stat(filepath.Join(home, path)))
		entries, _ := os.ReadDir(filepath.Join(home, path))
		for _, e := range entries {
			look(e.Info())
		}
	}
	return fmt.Sprint(count, " ", last)
}

// NeedsFolder says that nobody knows where its login is, so the person has to say it before it can run in the sandbox.
func NeedsFolder(k settings.Kind) bool {
	a := Of(k)
	return len(k.Login) == 0 && (a == nil || len(a.Login) == 0)
}

// Asks says whether not everything is allowed, so an agent has to ask.
func Asks(p protocol.Permissions) bool {
	return slices.ContainsFunc([]protocol.Permission{p.Edit, p.Commands, p.Commit, p.PullRequest, p.PushMain, p.Deploy}, func(is protocol.Permission) bool { return is != protocol.Allow })
}
