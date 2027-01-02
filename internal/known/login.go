package known

import (
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

// ClaudeLogIn is shared by Claude's readiness check and the agent settings.
// https://code.claude.com/docs/en/troubleshoot-install#oauth-login-fails-in-wsl2-ssh-or-containers
const ClaudeLogIn = "Run `claude auth login` in a terminal on the Outpost machine. Without a browser there, open the printed login URL in a browser on another device, then paste the returned code into that terminal yourself. " +
	"Do it without CLAUDE_CONFIG_DIR, when you have set that: Outpost uses the login in ~/.claude"

const headlessSetup = "Set up this agent in a terminal on the Outpost machine, which may have no browser or desktop. Follow its documentation for device login or another supported headless method, such as a provider API key. The command shown here starts the agent for Outpost; it is not a login command. If no supported headless method is documented, stop and report that setup is blocked"

// HowToLogIn describes setup separately from the command that Outpost runs.
func HowToLogIn(k settings.Kind) string {
	if k.ID == protocol.ClaudeCode {
		return ClaudeLogIn
	}
	a := Of(k)
	if a == nil {
		return headlessSetup
	}
	switch a.ID {
	case "antigravity":
		return "Run `agy acp --login` in a terminal on the Outpost machine for a personal Google Account; open the printed link on another device and paste the returned code into that terminal yourself. An interactive `agy` session can also set up the login. For other accounts, follow Google's documented authentication or API key setup. Outpost reuses the cached login and never signs in automatically"
	// https://learn.chatgpt.com/docs/auth?surface=cli
	case "codex", "codex-acp":
		return "Run `" + a.LogIn + "` in a terminal on the Outpost machine. Open the printed URL in a browser on another device and enter the one-time code there. Device code login must be enabled in your ChatGPT account or workspace; if unavailable, follow Codex's documented headless alternatives"
	// https://kiro.dev/docs/cli/reference/cli-commands/#kiro-cli-login
	case "kiro":
		return "Run `" + a.LogIn + "` in a terminal on the Outpost machine. Open the printed URL in a browser on another device and enter the one-time code there"
	// https://docs.github.com/en/copilot/how-tos/copilot-cli/set-up-copilot-cli/authenticate-copilot-cli
	case "github-copilot-cli":
		return "Run `" + a.LogIn + "` in a terminal on the Outpost machine. In remote or headless environments it uses device login: open the printed verification URL in a browser on another device and enter the one-time code there"
	// https://docs.augmentcode.com/cli/setup-auggie/authentication
	case "auggie":
		return "Run `" + a.LogIn + "` in a terminal on the Outpost machine and follow its prompts, completing the browser step on another device"
	// https://opencode.ai/docs/cli/providers/
	case "opencode":
		return "Run `" + a.LogIn + "` in a terminal on the Outpost machine and choose your provider. Without a browser there, use the provider's supported device or authorization-code flow on another device, or choose API-key authentication"
	// https://raw.githubusercontent.com/block/goose/main/documentation/docs/getting-started/providers.md
	case "goose":
		return "Run `" + a.LogIn + "` in a terminal on the Outpost machine, choose Configure Providers, and configure a provider that supports headless use, such as one with an API key"
	// https://qwenlm.github.io/qwen-code-docs/en/users/configuration/auth/
	case "qwen-code":
		return "Run `qwen` in a terminal on the Outpost machine and use `/auth` to configure a provider with an API key, or follow Qwen's documented headless provider setup"
	// https://github.com/cline/cline/blob/main/docs/cli/cli-reference.mdx#auth-options-provider
	case "cline":
		return "Run `cline auth` in a terminal on the Outpost machine and choose an API-key provider. This setup works without a browser or desktop; enter the key in the agent's own setup, not in the chat"
	// https://cursor.com/docs/cli/reference/parameters
	case "cursor":
		return "Set up Cursor in a terminal on the Outpost machine using a Cursor API key through `CURSOR_API_KEY`, as its headless authentication documentation describes. Make sure the Outpost service receives that environment variable; setting it only in a temporary shell is not enough"
	default:
		return headlessSetup
	}
}
