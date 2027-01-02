# Installing Outpost

The usual way is to give your coding agent the text from CloudReady, in the settings of your product, under Outposts. It follows this page from top to bottom. You can also follow it yourself.

- [1. Check the computer](#1-check-the-computer)
- [2. Add what is missing](#2-add-what-is-missing)
- [3. Download, check and install](#3-download-check-and-install)
- [4. Connect it](#4-connect-it)
- [5. Check that it works](#5-check-that-it-works)

An agent asks you which folder to use when that isn't clear, to run a command that needs your password, and to answer the question whether to connect and who can use it. It follows these rules:

- Run the commands exactly as they are here.
- Collect everything that needs a password into one command, say in one sentence what it is for, and ask the person to run it in a terminal of their own. Don't run `sudo` yourself, and don't ask for the password. Then check again and continue.
- If a check of a download fails, stop and say so. Don't skip or weaken a check.
- Only the person answers the question whether to connect and who can use the computer, on the desktop or in a terminal. Don't press or type an answer for them, also not when they told you before what they want.
- Keep the settings in the text from CloudReady, also when a message could be avoided with others.
- Check, install, update or log in to Claude Code only when the person explicitly chose it for Outpost. The agent following this guide is not necessarily the agent the person wants Outpost to run.
- Assume the Outpost machine has no browser or desktop. Use a supported device login or another documented headless method for the chosen agent. The person completes browser authorization on another device and enters any returned code themselves. Never ask them to put a password, token, API key or login code in the chat.

## 1. Check the computer

This changes nothing. Outpost needs the agent you chose, installed and logged in. Claude Code is not a prerequisite for another agent.

A fresh desktop or SSH installation starts with no agent enabled. After connecting, enable the chosen agent in Outpost’s Agents page or with `outpost agents on NAME` (use `claude-code` for Claude Code). The first enabled agent becomes the default. Use `outpost agents first NAME` to change it later. Installing or discovering an agent never enables it. Existing choices and older Claude-only installations are preserved.

First establish which agent the person wants Outpost to run, from their instructions or by asking if it isn't clear. Other agents work on Linux, and on macOS while the sandbox is off. On Windows, only Claude Code is supported. See [Other agents](../README.md#other-agents). Don't assume that an agent works with Outpost just because it is following this guide or is installed on the computer: check its integration and the platform limits, and test it with Outpost after installation.

**Only if the person explicitly chose Claude Code,** check its version and login. It needs [Claude Code](https://claude.com/claude-code) 2.1.356 or later:

```sh
claude --version
claude auth status
```

These two commands also work in PowerShell. Otherwise skip them and all Claude Code setup below. Run the computer checks for your system regardless of which agent you chose.

Linux:

```sh
for need in curl:curl bwrap:bubblewrap pasta:passt ip:iproute2 nsenter:util-linux bash:bash; do
  PATH=$PATH:/usr/sbin:/sbin command -v ${need%:*} >/dev/null || echo "missing package: ${need#*:}"
done
[ -e /dev/fuse ] || echo "missing: /dev/fuse"
if [ -n "$DISPLAY$WAYLAND_DISPLAY" ] && [ ! -e /etc/alpine-release ]; then
  PATH=$PATH:/usr/sbin:/sbin ldconfig -p | grep -q libwebkit2gtk-4.1.so.0 || echo "missing package: libwebkit2gtk-4.1-0"
fi
if [ "$(cat /proc/sys/kernel/apparmor_restrict_unprivileged_userns 2>/dev/null)" = 1 ]; then echo "AppArmor: one more command in step 5"; fi
for old in ~/.local/bin/outpost ~/.local/bin/ground-control; do [ ! -e $old ] || echo "found: $old"; done
```

macOS:

```sh
for old in ~/.local/bin/outpost ~/.local/bin/ground-control; do [ ! -e $old ] || echo "found: $old"; done
```

Windows, in PowerShell:

```powershell
Get-CimInstance Win32_OperatingSystem | Select-Object Caption, BuildNumber
Get-Command pwsh, git -ErrorAction SilentlyContinue | Select-Object Name, Version
foreach ($old in 'cloudready-outpost\outpost.exe', 'ground-control\ground-control.exe') {
  if (Test-Path "$env:LOCALAPPDATA\Programs\$old") { "found: $env:LOCALAPPDATA\Programs\$old" }
}
```

What to do with the result:

- **The person explicitly chose Claude Code, and it is missing or older.** Install it as [its guide](https://code.claude.com/docs/en/setup) says if missing, or run `claude update` if older. Only for that choice, if it isn't logged in, run `claude auth login` on the Outpost machine. Open its printed login URL in a browser on another device, then have the person paste the returned code into the waiting terminal. See [Claude's SSH login instructions](https://code.claude.com/docs/en/troubleshoot-install#oauth-login-fails-in-wsl2-ssh-or-containers).
- **The person chose another agent.** Follow that agent's own installation instructions and [headless login setup](#agent-login-without-a-desktop), within the platform limits above. Don't install or update Claude Code for it. After installing Outpost, use [Other agents](../README.md#other-agents) to enable or add the chosen agent and test it. An installed command alone doesn't establish compatibility.
- **On Windows,** the sandbox needs Windows 11, version 24H2 (build 26100) or later, with the updates of October 2026 or later, and PowerShell 7 or Git for Windows 2.98 or later. Windows Server has none. Without the sandbox, commands of agents can open whatever you can, so decide first whether to continue. See [The sandbox on Windows](building.md#the-sandbox-on-windows).
- **`outpost` is there.** Run `outpost status`. If the computer is connected already, there is nothing to install. To update, see [Update](#update).
- **`ground-control` is there.** That is version 0.1, which was called Ground Control. Outpost doesn't take over its settings or login. An agent says what it found, and asks before it removes it. To remove it, run `ground-control uninstall` with its full path, then delete the program.

### Agent login without a desktop

Run setup in a terminal on the Outpost machine as the user who runs Outpost. A browser on your laptop or phone completes device authorization; the Outpost machine needs no desktop. Use only options supported by the installed version. The command names and ACP or app-server arguments shown by Outpost are runtime commands, not commands to log in. Keep those runtime commands unchanged.

| Chosen agent | Setup on the Outpost machine |
| --- | --- |
| Claude Code | `claude auth login`; open the printed login URL on another device and paste the returned code into the waiting terminal. Outpost uses the login in `~/.claude`, so who keeps it in another folder with `CLAUDE_CONFIG_DIR` has to log in there too: `env -u CLAUDE_CONFIG_DIR claude auth login` on Linux and macOS. [SSH login guide](https://code.claude.com/docs/en/troubleshoot-install#oauth-login-fails-in-wsl2-ssh-or-containers) |
| Antigravity CLI | Run interactive `agy`, or `agy acp --login` for a personal Google Account. Over SSH, open the printed link on another device and paste the returned code into the terminal yourself. The sandbox can reuse only logins available inside it. A login kept in the desktop keyring can still produce an authentication error. Never expose the host keyring to a sandbox. Other accounts can use Google's documented authentication or API key setup. [ACP setup and authentication](https://antigravity.google/docs/ide/extensions/acp/) |
| Gemini CLI | Follow the installed CLI's documented authentication in its own terminal setup. Outpost leaves its authentication and workspace trust unchanged, like other third-party ACP agents. |
| Codex, including Codex over ACP | `codex login --device-auth`; open the printed URL on another device and enter its code there. Device code login must be enabled in the account or workspace. If unavailable, use a documented headless fallback. [Authentication](https://learn.chatgpt.com/docs/auth?surface=cli) |
| GitHub Copilot | `copilot login`; remote and headless environments use device login. Open its verification URL on another device and enter the displayed code there. [Authentication](https://docs.github.com/en/copilot/how-tos/copilot-cli/set-up-copilot-cli/authenticate-copilot-cli) |
| Kiro CLI | `kiro-cli login --use-device-flow`; open its URL on another device and enter the displayed code there. [CLI reference](https://kiro.dev/docs/cli/reference/cli-commands/#kiro-cli-login) |
| Auggie | `auggie auth login --headless`; follow its prompts and complete the browser step on another device. [Authentication](https://docs.augmentcode.com/cli/setup-auggie/authentication) |
| OpenCode | `opencode auth login`; choose a provider with a supported device or authorization-code flow, or API-key authentication. [Providers](https://opencode.ai/docs/cli/providers/) |
| Goose | `goose configure`; choose Configure Providers and configure a provider that supports headless use, such as one with an API key. [Provider setup](https://github.com/block/goose/blob/main/documentation/docs/getting-started/providers.md) |
| Qwen Code | Run `qwen` and use `/auth` to configure an API-key provider, or follow its documented headless provider setup. [Authentication](https://qwenlm.github.io/qwen-code-docs/en/users/configuration/auth/) |
| Cline | Run `cline auth` and choose an API-key provider in its terminal setup. [CLI reference](https://github.com/cline/cline/blob/main/docs/cli/cli-reference.mdx#auth-options-provider) |
| Cursor | Configure a Cursor API key through `CURSOR_API_KEY` in the Outpost service's environment, following its headless authentication documentation. A model provider's API key is not a Cursor API key. [CLI reference](https://cursor.com/docs/cli/reference/parameters) |
| Every other listed agent, and custom agents | Check the installed agent's documentation for device login or another supported headless method, such as a provider API key. Do not assume that its normal login command or ACP command can sign in without a local browser. If no supported method is documented, stop and report the setup blocker. |

The person enters secrets only into the agent's own terminal prompt or documented local credential setup. If a method uses environment variables, ensure the Outpost service receives them as that agent documents; setting one only in a temporary setup shell may not reach the service. After setup, run Outpost's test again. A successful login does not establish platform compatibility or that the agent can honor Outpost's permissions.

### Agent commands and PATH

Outpost uses names such as `agy`, `codex`, and `claude` when they are on its PATH. If a built-in agent is missing from PATH, discovery checks the usual installation folders and uses a full path as a fallback. This applies to desktop and SSH installations; the Outpost process needs the PATH, which may differ from an interactive terminal's PATH. Use Refresh on Settings → Agents to rescan immediately, including `~/.local/bin`; regular scans also find later installations. Restart Outpost after changing its process environment. Refresh never installs, signs in or enables an agent.

Command names stay names when saved and resolve again for tests and launches. Explicit paths stay explicit, including previously saved full paths; remove and add an agent again to switch it to a command name. Custom command arguments are preserved. Outpost executes commands directly and does not expand shell aliases or functions. For extra default flags, use an executable wrapper on Outpost's PATH that forwards arguments. For example, place a script named `agy` in a directory earlier on PATH:

```sh
#!/bin/sh
exec /opt/antigravity/bin/agy --your-supported-flag "$@"
```

Replace the wrapped executable and flag with those of your installation. Use a different path for the real executable to avoid recursively calling the wrapper. Outpost still supplies its required ACP or app-server arguments. A wrapper does not change Outpost's permissions; configure those separately as usual. The shell-script example requires the sandbox to be off: the sandbox rejects shell wrappers under its existing rules. With the sandbox on, use an executable wrapper supported by the sandbox instead.

### Agent permissions and opt-in

Review the agent's documented approval rules for your own trusted workflow. Outpost's add flag, `outpost agents on antigravity -y` (or `--yes`), skips only the confirmation to add a detected known agent. It never changes the agent's approvals, trust, authentication or website permissions. Keep the ordinary command `outpost agents on antigravity` when you want interactive confirmation. Running Outpost tests before enabling; a stopped Outpost saves an unverified choice and tests before first use.

Antigravity CLI and Gemini CLI remain separate agents. Discovery does not migrate a selection, transfer policies or change the default. Gemini CLI uses ordinary ACP checks and keeps its existing saved choices. In `outpost agents`, recognized Gemini detection shows “Upgrade to Antigravity CLI - Gemini CLI is deprecated and not well supported”. Settings → Agents shows “Gemini CLI (gemini) is legacy. We recommend using Antigravity CLI (agy) for a better experience”.

## 2. Add what is missing

On Linux, put all missing packages into one command:

| Distribution | Command |
| --- | --- |
| Ubuntu, Debian, Linux Mint | `sudo apt update && sudo apt install <packages>` |
| Fedora | `sudo dnf install <packages>`, with `iproute` for `iproute2` and `webkit2gtk4.1` for `libwebkit2gtk-4.1-0` |
| Arch Linux | `sudo pacman -S <packages>`, with `webkit2gtk-4.1` for `libwebkit2gtk-4.1-0` |
| Alpine Linux | `sudo apk add <packages> iproute2 util-linux-misc`. The check doesn't notice when these two are missing |

`libwebkit2gtk-4.1-0` is for the window of Outpost. Agents run without it.

If `/dev/fuse` is missing, add this to the same command:

```sh
&& echo fuse | sudo tee /etc/modules-load.d/cloudready-outpost.conf && sudo modprobe fuse
```

On Windows, `winget install --id Microsoft.PowerShell` installs PowerShell 7. Windows may ask you to allow that. macOS needs nothing more.

## 3. Download, check and install

Each release has one program for each system, and for Linux a second one with the window of Outpost. The commands below download it, check it and put it in place. Run the block of your system as a whole. It ends with the version of Outpost. If it stops before that, a download or a check failed, and nothing was installed.

The check uses the [GitHub CLI](https://cli.github.com), `gh`, in a current version, without an account or login. If yours is missing or too old, the commands download the official release of the GitHub CLI into a temporary folder, compare it with the checksums of that release, use it for this check only and delete it. Nothing is installed for that, and no password is needed.

Outpost is checked in two ways:

- **The checksum** shows that the file arrived complete. It is published next to the file, so it doesn't show who made it.
- **The attestation** is a statement, signed with a certificate that GitHub Actions got for that run, that the release workflow of this repository built exactly this file from the tag of the release.

Neither shows that the program is free of faults. The source is all in this repository.

### Linux

```sh
sh <<'EOF'
  set -eu
  repo=oknormal/cloudready-outpost
  case $(uname -m) in x86_64) arch=amd64 ;; aarch64 | arm64) arch=arm64 ;; *) echo "There is no release for $(uname -m)"; exit 1 ;; esac
  file=outpost-linux-$arch
  window=outpost-window-linux-$arch
  tmp=$(mktemp -d)
  trap 'rm -rf "$tmp"' EXIT
  cd "$tmp"
  latest() { found=$(curl -sSfLo /dev/null -w '%{url_effective}' "https://github.com/$1/releases/latest") && echo "${found##*/}"; }

  gh=gh
  if ! gh attestation verify --help 2>/dev/null | grep -q -- --source-ref; then
    v=$(latest cli/cli)
    v=${v#v}
    cli=gh_${v}_linux_$arch
    url=https://github.com/cli/cli/releases/download/v$v
    curl -sSfLO "$url/$cli.tar.gz" -O "$url/gh_${v}_checksums.txt"
    grep " $cli.tar.gz\$" "gh_${v}_checksums.txt" | sha256sum -c -
    tar -xzf "$cli.tar.gz"
    gh=$tmp/$cli/bin/gh
    export TMPDIR="$tmp" GH_CONFIG_DIR="$tmp/config" XDG_CACHE_HOME="$tmp/cache" XDG_STATE_HOME="$tmp/state" XDG_DATA_HOME="$tmp/data"
  fi

  tag=$(latest "$repo")
  url=https://github.com/$repo/releases/download/$tag
  curl -sSfLO "$url/$file" -O "$url/SHA256SUMS" -O "$url/attestations.jsonl"
  grep -q " $window\$" SHA256SUMS || window= # releases before the window
  [ -z "$window" ] || curl -sSfLO "$url/$window"
  for one in "$file" $window; do
    grep " $one\$" SHA256SUMS | sha256sum -c -
    "$gh" attestation verify "$one" --repo "$repo" --bundle attestations.jsonl \
      --signer-workflow "$repo/.github/workflows/release.yml" --source-ref "refs/tags/$tag" --deny-self-hosted-runners
    echo "The checksum and the attestation of $one $tag are right"
  done
  mkdir -p ~/.local/bin
  [ -z "$window" ] || install -m 755 "$window" ~/.local/bin/outpost-window
  install -m 755 "$file" ~/.local/bin/outpost
  ~/.local/bin/outpost version
EOF
```

`outpost-window` is the window of Outpost, which the icon and "CloudReady Outpost" among your apps open. It has to be in the same folder as `outpost` and of the same version. It uses WebKitGTK 4.1, which many desktops have: see [The window](building.md#the-window) for the package. Where it can't open, the icon has a menu instead, and nothing else is missing.

### macOS

```sh
sh <<'EOF'
  set -eu
  repo=oknormal/cloudready-outpost
  case $(uname -m) in x86_64) arch=amd64 ;; arm64) arch=arm64 ;; *) echo "There is no release for $(uname -m)"; exit 1 ;; esac
  file=outpost-darwin-$arch
  tmp=$(mktemp -d)
  trap 'rm -rf "$tmp"' EXIT
  cd "$tmp"
  latest() { found=$(curl -sSfLo /dev/null -w '%{url_effective}' "https://github.com/$1/releases/latest") && echo "${found##*/}"; }

  gh=gh
  if ! gh attestation verify --help 2>/dev/null | grep -q -- --source-ref; then
    v=$(latest cli/cli)
    v=${v#v}
    cli=gh_${v}_macOS_$arch
    url=https://github.com/cli/cli/releases/download/v$v
    curl -sSfLO "$url/$cli.zip" -O "$url/gh_${v}_checksums.txt"
    grep " $cli.zip\$" "gh_${v}_checksums.txt" | shasum -a 256 -c -
    unzip -q "$cli.zip"
    gh=$tmp/$cli/bin/gh
    export TMPDIR="$tmp" GH_CONFIG_DIR="$tmp/config" XDG_CACHE_HOME="$tmp/cache" XDG_STATE_HOME="$tmp/state" XDG_DATA_HOME="$tmp/data"
  fi

  tag=$(latest "$repo")
  url=https://github.com/$repo/releases/download/$tag
  curl -sSfLO "$url/$file" -O "$url/SHA256SUMS" -O "$url/attestations.jsonl"
  grep " $file\$" SHA256SUMS | shasum -a 256 -c -
  "$gh" attestation verify "$file" --repo "$repo" --bundle attestations.jsonl \
    --signer-workflow "$repo/.github/workflows/release.yml" --source-ref "refs/tags/$tag" --deny-self-hosted-runners
  codesign --verify --strict --check-notarization -R=notarized "$file"
  echo "The checksum, the attestation and the signature of $file $tag are right"
  mkdir -p ~/.local/bin
  install -m 755 "$file" ~/.local/bin/outpost
  ~/.local/bin/outpost version
EOF
```

The program is signed with a Developer ID and notarized by Apple. `codesign -dvv ~/.local/bin/outpost` shows who signed it. The check of the notarization asks Apple, so it needs a connection. A file that was downloaded with a browser needs one too when it is first run.

### Windows

In PowerShell, on Windows 10 or later. From another shell, save the block as a `.ps1` file and run it with `powershell -ExecutionPolicy Bypass -File <file>`.

```powershell
& {
  $ErrorActionPreference = 'Stop'
  $repo = 'oknormal/cloudready-outpost'
  $machine = (Get-ItemProperty 'HKLM:\SYSTEM\CurrentControlSet\Control\Session Manager\Environment').PROCESSOR_ARCHITECTURE
  $arch = if ($machine -eq 'ARM64') { 'arm64' } else { 'amd64' }
  $file = "outpost-windows-$arch.exe"

  function Get-Latest($repository) {
    $found = curl.exe -sSfLo NUL -w '%{url_effective}' "https://github.com/$repository/releases/latest"
    if ($LASTEXITCODE) { throw 'GitHub could not be reached' }
    $found.Split('/')[-1]
  }
  function Get-ReleaseFile($url) {
    curl.exe -sSfLO $url
    if ($LASTEXITCODE) { throw "Downloading $url failed" }
  }
  function Test-Checksum($name, $list) {
    $line = Select-String -Path $list -Pattern "  $name$"
    $bytes = [IO.File]::ReadAllBytes((Convert-Path $name))
    $hash = [BitConverter]::ToString([Security.Cryptography.SHA256]::Create().ComputeHash($bytes)).Replace('-', '')
    if (-not $line -or $hash -ne $line.Line.Split(' ')[0]) { throw "The checksum of $name differs" }
  }

  $tmp = New-Item -ItemType Directory (Join-Path $env:TEMP "cloudready-outpost-$(Get-Random)")
  $config = $env:GH_CONFIG_DIR
  $temp = $env:TMP
  Push-Location $tmp
  try {
    $gh = 'gh'
    if (((cmd /c 'gh attestation verify --help 2>nul') -join "`n") -notmatch '--source-ref') {
      $v = (Get-Latest 'cli/cli').TrimStart('v')
      $cli = "gh_${v}_windows_$arch"
      $url = "https://github.com/cli/cli/releases/download/v$v"
      Get-ReleaseFile "$url/$cli.zip"
      Get-ReleaseFile "$url/gh_${v}_checksums.txt"
      Test-Checksum "$cli.zip" "gh_${v}_checksums.txt"
      & "$env:SystemRoot\System32\tar.exe" -xf "$cli.zip"
      if ($LASTEXITCODE) { throw 'Unpacking the GitHub CLI failed' }
      $gh = Join-Path $tmp 'bin\gh.exe'
      $env:GH_CONFIG_DIR = Join-Path $tmp 'config'
      $env:TMP = $tmp
    }

    $tag = Get-Latest $repo
    foreach ($name in $file, 'SHA256SUMS', 'attestations.jsonl') {
      Get-ReleaseFile "https://github.com/$repo/releases/download/$tag/$name"
    }
    Test-Checksum $file 'SHA256SUMS'
    & $gh attestation verify $file --repo $repo --bundle attestations.jsonl --signer-workflow "$repo/.github/workflows/release.yml" --source-ref "refs/tags/$tag" --deny-self-hosted-runners
    if ($LASTEXITCODE) { throw 'The check of the attestation failed' }
    "The checksum and the attestation of $file $tag are right"

    $folder = New-Item -ItemType Directory -Force "$env:LOCALAPPDATA\Programs\cloudready-outpost"
    Copy-Item $file "$folder\outpost.exe"
    & "$folder\outpost.exe" version
  }
  finally {
    $env:GH_CONFIG_DIR = $config
    $env:TMP = $temp
    Pop-Location
    Remove-Item -Recurse -Force $tmp -ErrorAction SilentlyContinue
  }
}
```

The program is put in `%LocalAppData%\Programs\cloudready-outpost`, which isn't in PATH.

The Windows files aren't signed:

- A file that was downloaded with a browser and is opened from Explorer shows "Windows protected your PC". "More info" and then "Run anyway" starts it. Check the file first. The steps above don't mark the file as downloaded, so Windows doesn't ask.
- Where Smart App Control is on, Windows blocks unsigned programs that it doesn't know, and has no exception for a single one.

## 4. Connect it

### With a product pairing code

Run `outpost open` on the computer. If the program is outside your PATH, use `~/.local/bin/outpost open` on Linux or macOS. In Windows PowerShell use `& "$env:LOCALAPPDATA\Programs\cloudready-outpost\outpost.exe" open`.

In CloudReady, go to the product’s **Settings → Outposts → Connect an Outpost** and create a pairing code. In the Outpost window, go to **Products → Connect a product** and enter that code. Check the product name and choose a folder dedicated to it. Each product gets its own connection and workspace.

Once CloudReady shows the new connection, open its **Permissions** to grant access. The computer operator approves use in Outpost **Permissions**. One-time pairing codes expire after 10 minutes. A new code can be created in CloudReady if needed.

### On a computer without a screen

On one that you reach over SSH, or that has no desktop, use the code in a terminal instead of the window, as the user who runs Outpost:

```sh
outpost products --connect <code> --folder <path>
outpost agents                      # which agents there are, and how to turn one on
outpost products --allow <product>  # once you chose in CloudReady who can use it
outpost products                    # shows whether all of that worked
```

This starts Outpost too. Without `--folder`, it suggests folders and asks for one. It shows the name of the product and the folder, and asks before it connects and before it allows anybody. Only you answer that, so an agent that set up Outpost leaves these commands to you when it has no terminal of its own to ask in. See [Products in a terminal](../README.md#products-in-a-terminal).

### With a legacy install command

During the transition, some CloudReady pages provide a setup command with a key. Run it in the folder that contains the projects of that product:

```sh
outpost install --key <key> …
```

To choose another folder than the one you are in, add `--folder <path>`. Its agents can open everything in that folder. When something else is in it too, such as projects of another product, an agent asks you first which folder to use. A new, empty one works as well: an agent can clone a public repository into it, and you any other. `outpost folders` changes it later, and each product that you connect later gets a folder of its own. See [The folder of a product](../README.md#the-folder-of-a-product).

If the folder of the program isn't in your PATH, type the full path instead of `outpost`: `~/.local/bin/outpost` on Linux and macOS, and `& "$env:LOCALAPPDATA\Programs\cloudready-outpost\outpost.exe"` in PowerShell on Windows.

The key works once, for 1 hour. Run this step after the others, and try the command even if it may be late. If it says that the key doesn't work, copy a new command: what is installed stays.

The command asks on your desktop, or in its terminal, whether to connect, and waits up to 10 minutes. When you chose in CloudReady that others can use the computer, it says how many people that are, and has "Only for me" too. Only you answer that. An agent gives the command that much time, or runs it in the background. Where there is no desktop and no terminal to ask in, run the command yourself in a terminal.

## 5. Check that it works

```sh
outpost status
```

It shows the connection and the settings, and names what is missing, with a command to fix it where one is known. Run the commands needed for the computer and the chosen agent, and `outpost status` again. A warning about Claude Code is not a reason to install, update or log in to it unless the person explicitly chose it. What needs a password goes into one command again, which the person runs.

For another agent, check it under **Agents** in the settings or with `outpost agents`, then enable or add it and test it as [Other agents](../README.md#other-agents) describes. Report a failed test or an unsupported platform; don't substitute Claude Code without the person's choice.

- **AppArmor** blocks sandboxes of programs that it doesn't know on Ubuntu 24.04 and later, and on some systems based on it. The command that allows Outpost is only known once it is installed and connected, so it comes now. It has several lines: pass it on as shown, with all of them. Until it has run, no agent starts.
- **The window of Outpost can't open** means that a package for it is missing. The next click opens it once that is installed, without starting Outpost again. Agents run without it.
- **No icon in the taskbar** needs nothing. "CloudReady Outpost" among the apps opens the window there. GNOME can take a few seconds until it shows a new app.
- **Agents can't show you pages** means that the guarded browser is missing something. Outpost works without it. An agent doesn't install a browser without asking.

At the end, an agent says in a few words what works and what doesn't.

## Without the GitHub CLI

Without `gh`, only the checksum can be checked, which doesn't show who made the file. If the GitHub CLI can't be used, [compile the program yourself](building.md) instead. On Linux and Windows, a build of the tag gives the same file as the release, so you can also [compare the two](building.md#compare-with-a-release).

## Update

Outpost can update itself while no agent works, from the version after 0.6 on. The setup asks whether it may, and [Updates](../README.md#updates) says how that goes. `outpost status` and the settings say whether it is out of date. To update right away, run `outpost update`, or press "Update" in the settings under General. "Check now" there looks for a release from today too.

To see which releases there are, it asks `api.github.com`, without any data about you or your computer.

### What an update checks

The same as the steps above, and nothing is installed without all of it:

1. The file has the checksum in `SHA256SUMS`.
2. Its attestation says that it was built by the workflow `release.yml` of `oknormal/cloudready-outpost`, for the tag of that release, on a runner of GitHub.
3. On macOS, its signature is valid and Apple notarized it.

For the attestation, Outpost downloads one fixed version of the GitHub CLI from its releases, compares it with a checksum that is in Outpost, and deletes it afterwards. It doesn't use a `gh` of yours or your login. That `gh` also asks `tuf-repo-cdn.sigstore.dev` and `tuf-repo.github.com` for the certificates that are valid now.

If your network only allows some addresses, an update needs all of these: `github.com`, `api.github.com`, `release-assets.githubusercontent.com`, `tuf-repo-cdn.sigstore.dev` and `tuf-repo.github.com`.

### By hand

An older version, one that you compiled and one whose program your user can't write don't update themselves. To update, run `outpost stop`, then step 3 of your system above, then `outpost start`, which also makes the entry among your apps right. Stopping ends the agents that run. They start again by themselves in their chats after `outpost start`, one after the other. What was said there is kept, and an agent that you stopped yourself stays stopped.

## Uninstall

`outpost uninstall` disconnects the computer and removes the settings, the images of agents, the autostart, the entry among your apps and other versions beside the program. Then delete the program, and on Linux also `outpost-window` beside it. Your projects stay, and so do the records that agents keep of their sessions, such as in `~/.claude` and `~/.codex`.

If you gave Outpost a profile for AppArmor, remove it with `sudo apparmor_parser -R /etc/apparmor.d/cloudready-outpost && sudo rm /etc/apparmor.d/cloudready-outpost`.

Run it while Outpost runs: only then can CloudReady be told about the products that were connected with a code. It names those that are left, and you press **Disconnect** at this computer there, under Outposts in the settings of the product.

### Queued messages in ACP agents

**Queued** means the agent answered a follow-up delivered with a CloudReady tool result during the same turn. If it makes no more CloudReady calls, the message waits for the next turn. No permission change is needed.

Immediate steering requires evidence from the installed transport: the active turn must continue and each follow-up must arrive once. A second prompt can cancel active work in transports without steering. An agent name or a successful tools check alone cannot establish support.

New connections use the product’s pairing code in **Outpost Settings → Products → Connect a product**. They require compatible protocol 14 support in CloudReady; they wait when the server is older. Account login is retained for an existing legacy shared connection, not as a fallback for new product setup. Legacy personal rules must be reviewed before upgrading; keep their existing connection while that review is outstanding.
