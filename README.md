# CloudReady Outpost

Outpost runs on your computer and starts a coding agent for each new chat in [CloudReady](https://cloudready.dev). You open a chat in the browser, and an agent is there. No terminal needed.

<img src="docs/window.png" width="400" alt="The window of Outpost, with a question of someone else’s agent on top">

## Features

- **One agent per chat.** Chats run side by side and don't wait for each other.
- **Your permissions.** You decide what agents may do, such as pushing branches or deploying. The settings are stored on your computer, and CloudReady can't change them.
- **A folder for each product.** You choose it once, such as `~/dev/shop`. An agent starts in the project of its chat and can work across the others in that folder.
- **Your starting prompt.** Write in CloudReady what every agent here should know, such as that this computer has a graphics card, and [what they can try](#the-starting-prompt).
- **Sandboxed.** Agents work in that folder, without access to your other files and logins. You can turn it off for your own agents, and they [work in all of your projects](#without-the-sandbox).
- **Docker included.** Agents build, run and push images in their sandbox, without access to the Docker of your computer. On Linux.
- **Guarded browser.** Agents show you their work in a browser window that is separate from yours. On Linux.
- **A browser for agents.** Agents can use Chrome in a sandbox of its own, without a window or in one where you [sign in yourself](#a-browser-for-agents). It is off until you allow it. On Linux.
- **A memory limit.** Agents and their tests can't use up the memory of your computer. The command that goes over the [limit](#memory) ends, and not the agent.
- **Take over from a terminal.** A chat whose agent runs in a terminal can move to Outpost. The old agent hands over its work.
- **In your taskbar.** See [which agents are running](#the-window), open their chats, answer what waits for you, change settings or stop them.
- **Linux, macOS and Windows.**

Outpost runs the agent you choose. On Linux, or on macOS without the sandbox, choose Codex or [any agent](#other-agents) that speaks the Agent Client Protocol (ACP). [Claude Code](https://claude.com/claude-code) is also supported on Linux, macOS and Windows.

## Requirements

- A CloudReady product owner or admin who can issue a pairing code
- Your chosen agent, installed and logged in: Claude Code 2.1.356 or later, or [another agent](#other-agents) on Linux or on macOS without the sandbox. Windows supports only Claude Code. Claude Code isn't required when you choose another agent
- On Linux: `bubblewrap`, `passt` and the kernel module `fuse`, which most distributions load by themselves. See the [packages for your distribution](docs/building.md#packages-for-the-sandbox)
- On Ubuntu 24.04 and later: an AppArmor profile for Outpost. `outpost status` shows the command that installs it, which needs `sudo` once
- On Windows, for the sandbox: Windows 11 24H2 or later with current updates, and PowerShell 7 or Git for Windows 2.98 or later. See [The sandbox on Windows](docs/building.md#the-sandbox-on-windows)
- On Linux, for the window: WebKitGTK 4.1, which many desktops have already. See [The window](docs/building.md#the-window) for the package
- On GNOME, for the icon in the taskbar: the extension [AppIndicator and KStatusNotifierItem Support](https://extensions.gnome.org/extension/615/appindicator-support/), which Ubuntu has already. Without it, Outpost is among your apps
- For the guarded browser and the browser for agents: Chrome, Chromium, Edge or Brave, not installed from Snap or Flatpak, and `xauth` on X11 for a window
- Optional: the [GitHub CLI](https://cli.github.com) to create pull requests

`outpost status` shows what is missing for the sandbox, both browsers and the window. It also names each product and its connection state, including an offline connection, an upgrade in progress or a pending disconnection. A connected product does not mean the other products are connected.

## Install

In the product’s CloudReady settings, go to **Outposts → Connect an Outpost**. Install Outpost on the computer and create a pairing code in CloudReady. On the computer, open **Products → Connect a product**, enter the code, then check the product and choose its folder. The computer connects using that product’s key. It can connect additional products the same way.

After CloudReady shows the connection, open that Outpost’s **Permissions** to choose who can see or use it. Approve use on the computer from **Permissions** in Outpost. You also control the sandbox, protected commands, and which local GitHub or deployment logins an agent may use. Existing personal Outposts can continue to connect during the rollout.

A computer without a screen, such as one that you reach over SSH, needs no window for that: `outpost products --connect <code>` connects it, and `outpost products --allow <product>` approves use. See [Products in a terminal](#products-in-a-terminal).

Existing account connections also support product model and reasoning choices. Keep the product's folder configured in Outpost; your own computer can discover and check its enabled agents while sharing and the sandbox are off. Catalogs refresh daily, on request and after reconnect without a work prompt. Choices are verified again before managed work starts. Sharing and guest permissions still apply to other people's runs. An older client or server can continue default starts, but needs the account protocol 13 update for product choices; legacy paired connections keep protocol 12, while new product-only connections require protocol 14. Each product has its own choices, even on the same computer, and previous personal choices are not copied into them.

[Installing Outpost](docs/installing.md) has the same steps for each system, with how to check a download, so you can also follow them yourself. The files for macOS are signed and notarized by Apple. The files for Windows aren't signed.

Outpost is tested automatically on Linux, macOS and Windows. On macOS, the sandbox is tested on an Intel processor and not on Apple silicon, and these tests don't cover Claude Code in it. Only Linux is also tested by hand, and nobody has seen the window on macOS or Windows yet, so reports and pull requests for macOS and Windows are welcome.

### Upgrade an existing connection

In **Products → Manage**, select **Use product key** for an eligible shared connection, then review its folder and confirm on the computer. Each product upgrades separately. Eligible shared agents keep their chats and continue working. Let a running personal agent or a terminal handoff finish before upgrading its product. Its chat remains available afterward. `outpost products --upgrade <product>` does the same in a terminal.

## How it works

1. Outpost opens an outgoing connection to CloudReady for each connected product. It doesn't open any ports.
2. When you start a chat, CloudReady asks Outpost for an agent.
3. Outpost checks your settings and starts the agent in the folder of the product, in the project that the chat is about if it finds it.
4. The agent connects to the chat.

CloudReady can only send a small, fixed set of messages. None of them can contain a command, a path or a setting, and anything unknown is rejected. The [protocol](PROTOCOL.md) describes every message.

## The folder of a product

Each product that a computer is connected to has a folder of its own there. Choose it when you approve that product in Outpost. For a legacy personal connection, `outpost install` takes the folder that you run it in or the one after `--folder`. `outpost connect` handles pending connections for legacy products in a terminal.

- **Every agent of a product can open everything in its folder**, including keys in files such as `.env`. With the sandbox on, it sees nothing of your other products. [Without it](#without-the-sandbox), the folder is only where your agents start.
- **No other product can be in it, in a folder in it, or around it**, also not through a link. Outpost suggests a new one, such as `~/products/shop`. It only moves your projects when you say so, and never copies or deletes them.
- **To change it**, choose "Products" in the settings of Outpost, or run `outpost folders`. Your agents that run keep the earlier one until you [restart them](#after-a-change), and those of others stop.
- **After an update from Outpost 0.3**, your products go on in the one folder that they share, for your own agents only. Their agents can open each other's projects until you give each product its own. When a product worked in one project there, and all worktrees of that are in it, Outpost suggests that project.
- **Projects can move along** when you give one of these products a new folder. See [Moving projects](#moving-projects).
- **An agent starts in the project that was used last for its product**, or else in the repository with the same name as the product. When there is neither, it starts in the folder itself. It can go to another project at any time, and push and create pull requests there.
- **Some folders are refused:** your home folder, system folders, folders with settings of your programs, and folders that contain Outpost or Claude Code itself. So are folders with more than 1000 repositories, including worktrees and submodules. Very long paths on macOS, and settings of Claude Code in most of the projects on Linux, can lower this limit: agents then don't start, and the local log says why. The same happens when a folder in it is yours but closed to you, because nothing in it could be protected.
- **Your Git login is only used for repositories that you agreed to.** The addresses of the remotes that are in the folder when its first agent starts count. A project that comes into the folder later can be from an agent, so Outpost asks you once about each new address before it pushes there, fetches from it or makes a pull request. Your answer counts for all agents of this product. Git settings that you have for some projects only (`includeIf`), such as another key for work, count as in your terminal, unless the file with them is in the folder of the product. This doesn't apply [without the sandbox](#without-the-sandbox).
- **Files of Git LFS go along with a push** when `git-lfs` is installed and they are on the same server as the repository. Otherwise nothing is pushed, and the agent is told why.
- **Git settings and hooks** of all projects in the folder are protected from agents, and so are the settings of Claude Code in them, and of other agents that you have and Outpost knows. See [Protected files](internal/sandbox/README.md#protected-files).
- **Settings of yours can be in the folder too**, such as in a repository with your dotfiles. Outpost protects those of Git and SSH there. Your shell runs others, such as `.bashrc`, with your full access, so look at what an agent changed in them.

### Moving projects

When products share a folder and you give one of them another, Outpost lists the projects that could move there. Those that seem to belong to the product are chosen: its agents worked there and no others did, or they have its name. You can change that, or start with an empty folder. Nothing moves before you say so in Outpost on this computer. CloudReady can't ask for it, and neither can an agent in the sandbox.

- **A repository moves with all of its worktrees** in the shared folder, and `git worktree repair` makes them find each other again. It needs Git 2.31 or later. A worktree elsewhere stays where it is. Changes that aren't committed stay as they are.
- **Moving is renaming**, so it only works on the same disk. Nothing is copied, deleted or replaced.
- **Outpost first looks for what is in the way:** an agent, a file that is there already, a link or a Git setting that would lead nowhere, a locked worktree that isn't there, or a program of yours that has a file open or works there. Then it moves nothing and says why. On Windows, open files are only noticed while moving, and everything moves back.
- **All of it moves, or nothing.** Each step is written down first. After a crash or a power cut, Outpost finishes the move or takes it back before any agent starts.
- **To undo it**, choose "Products" in the settings of Outpost, or run `outpost folders`. It works as long as nothing else is in the old places.
- **What has the old paths needs the new ones**, such as terminals, editors, scripts and Python environments. Claude Code keeps its sessions by path, so an agent whose project moved doesn't continue its old session, but starts with what its chat has.

## Who can use it

You choose under Outposts in the settings of a product whether others in it can use your computer for their agents. Nobody can before you also said yes on the computer itself. "Only for me" there counts, whatever CloudReady says.

- **Their agents run on your computer.** They use your logins for the agents you enable and Git, and for deploying when you allow it. You are asked before they use a [repository elsewhere](#the-folder-of-a-product) that is new. Pushes and commits have your name. They can open everything in the folder of that product.
- **With an agent other than Claude Code and Codex**, they may also be able to read its login, and what its program keeps of your own chats. Outpost refuses that when the agent asks before it reads a file, and not each one does. Turn off agents where that matters.
- **Each can have [permissions of their own](#permissions-of-one-person)**, never more than your own agents have.
- **They need the sandbox**, and a folder that no other product is in. When one of these ends, their agents stop.
- **You see which agents are there**, and can stop them. You don't see what their chats are about. But whoever runs a computer could read what agents did on it.
- **They get no window on your desktop**, and can't take over agents in your terminals.
- **The [agent limit](#the-settings)** counts yours and theirs together.
- **All agents share the processor and the processes of your computer**, without a limit for one of them. A command that takes too much slows down everything, or keeps programs from starting. For memory limits, see [Memory](#memory).

## The window

The icon of Outpost is in the taskbar, or in the menu bar of a Mac. A click on it opens the window. "CloudReady Outpost" among your apps opens it too, also on a desktop without such an icon, and starts Outpost when it isn't running. So does `outpost open`. It has the same names for this computer and for the chats as CloudReady, also after you rename one.

- **What waits for you** is at the top, such as a push to main, a new product or an agent that asks you something. A question of an agent in your own chat is answered in the chat. One of an agent of someone else can be answered here.
- **Your agents** come next, by product. A click on one opens its chat, and "Stop" stops it.
- **Agents of others** show whose they are and for which product, and nothing of their chats. You can stop them.
- **Migrate** is there when some of your agents run in a terminal and can move to Outpost. See [Agents in a terminal](#agents-in-a-terminal).
- **Settings** opens the [settings](#the-settings) in a window of their own.

It closes with Escape or a click beside it, and all of it works with the keyboard. It is light or dark as your system is. Questions that can't wait, such as whether to connect a product, open it by themselves.

### The settings

<img src="docs/settings.png" width="780" alt="The settings of Outpost, with a menu at the side and the permissions beside it">

They are a normal window, which you can move, resize and minimize. It stays open when you click elsewhere, and a click on the icon still opens the small one.

- **General** has the agent limit, the [memory limit](#memory), and the version with [whether it is out of date](#updates) and "Check now". There you can also rename this Outpost, stop all agents and quit.
- **Agents** has the agents of this computer, its default agent, and those that Outpost found and you can turn on. See [Other agents](#other-agents).
- **Permissions** has what agents may do, those of others too, and the sandbox. After a change, it offers to [restart your agents](#after-a-change).
- **Browser** has whether agents use a browser, and which one. See [A browser for agents](#a-browser-for-agents).
- **Products** shows each product’s folder and connection state. Manage changes its folder or key; you can also connect or disconnect a product. Disconnect stops that product’s agents on this computer.
- **Refused websites** is there when agents couldn't open some. You can add them to the list.

**The agent limit** is how many agents run at a time on this computer. One that waits for your permission to start has a place too. It counts at once, and also for agents of others. When you choose fewer than are running, none of them is stopped, and no new one starts until there is room. `outpost limit <number>` does the same.

### Memory

A few large tests at once can fill the memory of a computer until nothing on it answers. So all agents share a memory limit, together with everything that they start. Outpost works it out from the memory of the computer: 2 GB and a quarter stay free for everything else, but at most 20 GB, and never more than half.

| Your computer | All agents together | Each agent |
| --- | --- | --- |
| 8 GB | 4 GB | 3 GB |
| 16 GB | 10 GB | 5 GB |
| 32 GB | 22 GB | 11 GB |
| 64 GB | 46 GB | 16 GB |
| 128 GB | 108 GB | 16 GB |

You can choose another limit or turn it off, in the settings under General or with `outpost memory 24`, `outpost memory automatic` and `outpost memory off`. It counts at once, also for agents that run. With a lower limit than they use now, their largest commands end.

- **At the limit, the command ends.** That is the largest one, such as a test, and not the agent. The agent hears what was ended and why, and the window shows it below the agent for an hour. Other agents go on.
- **An agent can ask for more.** It says how much and why. The question comes up on this computer, with what the agent has now and what is free, and is also in the window and in `outpost approve`. You are asked each time, whatever your permissions are, and nobody can answer in CloudReady. What you allow counts until that agent ends. After a no, the agent can't ask again for 10 minutes. Without an answer for an hour, the question goes away and the limit stays.
- **It can't ask for all of it.** What the other agents use stays theirs. If the limit of all is too low, you change it in the settings.
- **New agents wait while memory is low.** They start by themselves, one after another, once there is room. So do those that come back after a restart. The window and `outpost status` say what one waits for.

What holds the limit depends on the system:

| System | What holds it |
| --- | --- |
| Linux 5.7 or later with cgroup v2 and systemd, which current distributions have | The kernel. It can't be exceeded |
| Other Linux systems, macOS, Windows | Outpost looks once a second and ends the largest command of an agent that is over. What grows faster than that can still fill the memory |

The settings say so when your system has no fixed limit. New agents wait for memory on all of them. On each of them, Outpost also ends the largest command of an agent when the computer has nearly nothing left.

Not everything that an agent can start is its own process. Containers of a Docker that runs on your computer belong to that Docker, and don't count. Without the sandbox, an agent can also start something outside of its group, such as with `systemd-run`. The Docker that agents have in the sandbox does count.

#### When an agent proposes one

You can ask your agent about these settings in its chat, such as why it can't open a website. It sees them with the tool `settings` of Outpost: what agents may do, the websites, the agents and the limit. It doesn't see which other people or products there are, what you wrote about a browser of your own, or where your logins are. What it sees can get into its chat.

To change one, it proposes that with `propose_settings`. Outpost then asks you on your computer, and shows what is now and what would be. **Only your press on "Change" there changes it,** or your answer to `outpost approve` in a terminal. A "yes" in the chat doesn't.

- **The question is in the words of Outpost.** From the agent there are only the names of websites in it. Read what would change before you press: an agent that read something harmful can propose it too, and so can one that a schedule started.
- **Only your own agents have these tools,** in a chat of their own. Those of others don't, and neither do agents that do something for [another agent](#when-agents-ask-each-other).
- **With a product key, no agent has them.** CloudReady then doesn't tell Outpost whose agent it is, so Outpost treats each like one of someone else. Use the window or the commands there.
- **Some settings are only yours:** the sandbox, what agents of others may do, which agents there are, logins, folders, and a browser of your own. An agent can only tell you where they are. It also can't propose Allow for deploys while a login for that is open, or Allow for the public internet of pages while agents don't have Allow for the internet.
- **When you say no,** it can't propose anything for a minute, and for longer after each further no.
- **When the settings change meanwhile,** the question goes away.

With the sandbox off, an agent can change the files of Outpost itself. Then this protects you from mistakes, and not from an agent that wants to get around it.

### Updates

Outpost can update itself. The setup asks whether it may, and an Outpost from before asks once. You can change it in the settings under General, or with `outpost update --by-itself on` or `off`. You are asked each time, so an agent that only runs that command can't. [Without the sandbox](#without-the-sandbox), a script can answer for you.

About once a day it looks for a release that is newer and has been out for at least a day. It downloads that, and checks its checksum and [who built it](docs/installing.md#what-an-update-checks). If a check fails or can't be done, nothing is installed, and the settings say so.

It then waits until no agent works and none is being tested. An agent that only waits for your next message doesn't count as working. One with a command or a subagent in the background does. If agents are never all idle, it keeps waiting. If the new version doesn't start, or doesn't connect to CloudReady, Outpost goes back to the present one with the settings from before.

- **After 3 days out of date,** it asks you on your desktop whether to update now, also when it may not update itself. It doesn't ask when the update failed or isn't possible here.
- **After 7 days,** CloudReady sends you an email if the only reason is that agents are still working. There is at most one for each version.
- **"Check now" in the settings** looks for a newer release right away, and also finds one that came out today. It only looks: to install what it found, press "Update". Outpost doesn't install such a release by itself before it has been out for a day.
- **"Update" in the settings, or `outpost update`,** updates right away. It first asks you and says how many agents that interrupts. They come back in their chats. `outpost update` checks first, so it finds a release from today too. The checks of the files are the same as when Outpost updates itself.

An Outpost that you compiled from source, or whose program your user can't write, doesn't update itself. The settings say why.

### When there is a menu instead

Where a click on the icon can't open the window, there is a menu. These are always on top:

- **Outpost settings** opens the settings, or says what is missing when they can't open.
- **Open cloudready.dev** opens the page of your Outposts, for the product that is connected here. With several products, you choose one.
- **Stop all agents** and **Quit Outpost**.

Below are all agents, by product, and first those that need you. Each has a menu of its own:

- **Your agent:** "Open chat in cloudready.dev" and "Stop this agent".
- **An agent of someone else:** "Stop this agent", and its question when it has one, with "Allow once" and "Don't allow". A command that is too long for the menu is answered in the window of Outpost.

When not all of them fit, the others are together in one entry at the end, such as "12 more agents". Above the agents, the menu says when Outpost is logged out or can't reach CloudReady, and when a product waits for your answer.

While the menu is open, its entries stay where they are. On Cinnamon this ends after 15 seconds, because it doesn't tell Outpost when a menu closes.

The window needs WebKitGTK 4.1 on Linux and WebView2 on Windows, which many computers have already. See [The window](docs/building.md#the-window) for the package.

Without the window, settings are changed with commands: `outpost products`, `permissions`, `limit`, `folders`, `websites`, `agents`, `login` and `logout`. `outpost help` shows all of them.

### Products in a terminal

`outpost products` does what the settings have under "Products", and "Product access" under "Permissions". It also starts Outpost on a computer that was never set up.

```sh
outpost products                                          # the connection and folder of each, and what waits for you
outpost products --connect AB3CD-EF5GH --folder ~/products/shop   # a folder that isn't there yet is made
outpost products --allow Shop                             # its people can run agents here. --revoke takes that back
outpost products --new-key AB3CD-EF5GH --product Shop     # a replacement code from "Rotate key" in CloudReady
outpost products --upgrade Shop                           # a key of its own, in place of your account
outpost products --disconnect Shop
```

- **Without `--folder`**, it suggests folders and asks for one.
- **It asks before it does any of that**, on your desktop or in the terminal, because an agent can have run it. Only `--revoke` asks nothing, as it only takes away.
- **When two products have the same name**, take one by its id, which the message shows.

### On GNOME, and with Wayland

- **GNOME** always opens a menu when you click the icon. "Outpost settings" at its top opens the settings, and a double click on the icon opens the window.
- **With Wayland**, the small window is a normal one with a title bar too, because the desktop decides where it is. It stays open until you close it.
- **Questions come as a notification with Wayland**, so that no window takes the keyboard while you type. A press on it opens the window at that question. The notification has no "Allow" for a command, because a desktop can cut a long one there. The window shows all of it.

## When an agent can't continue

Outpost tells CloudReady, so that you see it in the chat and not only in a log:

- **A message was flagged.** When Claude's safeguards flag a message, you choose in the chat: another model does it, or it isn't done and you write a new one. Nothing happens until you choose. Outpost has Claude Code ask, also when your own settings let it switch by itself. If it switches without asking all the same, such as because of a setting of your organization, the agent is told to say so in the chat. After "not done", the message is still in the history of the agent, so a later one can be flagged again. You are asked again then.
- **The usage limit is reached.** The chat shows when it ends, if the agent says that. Afterwards, Outpost tells the agent to continue what the limit stopped. With other agents on your computers, the chat also has "Continue with…". A new chat starts with another agent then, unless you chose one yourself.
- **A turn failed.** The last message may not be done.
- **Something else.** Outpost doesn't know what Claude Code waits for.

**After a restart, an update or a crash,** the agents that ran come back by themselves, one after the other. Each is a new agent in the same chat: it hears what was said there, and looks at how far the one before got. An agent that you stopped stays stopped, also with "Stop all agents" right before.

What Claude Code says about it stays in the log on your computer. Of any other agent the chat shows one line of its own words. This needs a CloudReady that knows it. With an older one, a flagged message isn't done, and no other model gets it.

## Messages while an agent works

An agent gets your message before its next step, usually within a few seconds, and answers it. Nothing is stopped: a command that it waits for continues in the background, and the agent hears when it is done. A push or another tool of Outpost is finished first. While the agent waits for a permission, it gets the message once you answered that.

With "Send now" in the chat, the agent also stops what it is writing. If it waits for a permission at that moment, that request is taken back, and the agent asks again if it still needs it. While you have to choose what happens with a flagged message, your new one waits until you chose. This needs a CloudReady that knows it. With an older one, the agent gets the message the next time that it uses its chat.

## Other agents

An agent works with Outpost when a command starts it and it speaks version 1 of the [Agent Client Protocol](https://agentclientprotocol.com) (ACP) over its input and output. Outpost doesn't have to know it. Any other program that takes a message and prints an answer works too, and [can only reply](#agents-that-only-reply). [Codex](#codex) has a way of its own. All of this works on Linux, and on macOS while the sandbox is off. On Windows it doesn't yet, and Outpost says so.

A fresh install has no enabled agent, on desktop or over SSH. Turn on the agent you want in Outpost’s Agents page or with `outpost agents on NAME`, including `outpost agents on claude-code` if you choose Claude Code. The first agent you enable becomes the default; choose another enabled agent with “Make default” or `outpost agents first NAME`. Installing an agent never enables it or changes your choice. Existing agent choices and older Claude-only installations are preserved.

Outpost finds agents that it has on its list, such as Codex, Antigravity CLI, OpenCode or Goose, also when you install one later. It starts none of them before you turn it on. You add any other one by its command. Both are in the settings under "Agents". Refresh rescans immediately, even when the list is empty, and never starts or enables an agent. Antigravity CLI uses `agy acp` and stays separate from existing Gemini CLI choices. Or use a terminal:

```sh
outpost agents                                      # those that you have, and those that were found
outpost agents on goose                             # one that was found
outpost agents first goose                          # choose the default
outpost agents add Quill --login ~/.quill -- quill acp
outpost agents test quill                           # once more
outpost agents off quill                            # or on, or remove
```

Over SSH, run these commands in an interactive terminal as the user who runs Outpost. For Antigravity CLI, sign in with interactive `agy`, or `agy acp --login` for a personal Google Account; complete the printed link and code steps yourself. Then run `outpost agents on antigravity`. If already enabled, use `outpost agents test antigravity`. A spinner marks the current check and ✓ marks a pass. Failed checks include a suggested fix. Press Ctrl+C to stop. Redirected output records changes without animation.

For a detected known agent, `outpost agents on antigravity -y` (or `--yes`) explicitly approves adding it without the desktop or terminal confirmation. This skips only that confirmation: Outpost still tests the agent, reports failures and asks about required website access. If Outpost is stopped, it saves the agent and tests it before its first chat. These flags are only for detected known agents; custom commands added with `agents add` still need interactive approval. For an agent already added, use `outpost agents on NAME` without the flag. Agent permissions, the sandbox and login settings stay as they were.

- **Nothing runs before you said yes.** Outpost shows the command for approval on the desktop or in your terminal when there is no desktop, unless you explicitly approve a detected known agent with `-y` or `--yes`.
- **It is tested first.** Outpost sends it a few short messages in an empty folder, which uses a little of its plan. You see CloudReady tool access, command access, file editing and session recovery. Green means a check passed unattended, yellow means approval is needed and red means blocked or failed. Untested operations are listed separately. It is tested again when its version or the sandbox changes. What it says about itself doesn't count.
- **When it can't be used,** the test says why, such as that it wants a terminal, and shows what the program wrote.
- **It uses the login that is on your computer already.** Outpost keeps none. Set up the agent in a terminal on the Outpost machine, assuming it has no browser or desktop. Use its supported device login or another documented headless method; [agent login setup](docs/installing.md#agent-login-without-a-desktop) lists known methods. The command shown in Agents, including its command name (or fallback full path) and ACP arguments, is what Outpost runs after setup, not a login command. In the sandbox the agent finds only its own login: for one that isn't on the list of Outpost, you name the folder with `--login`. It can change everything in that folder, also settings that your own copy of that agent goes by.
- **Websites:** with "Only these websites" and the sandbox, the test asks about each one that the agent can't work without. Your yes is only for this agent.
- **Remove** takes it off the list. Its program, its login and its settings stay as they are.
- **CloudReady hears** its name, its version, whether it is ready and what it can do, and never the command.
- **Sharing an Outpost** gives people with permission to use it access to all its enabled agents. Their agents run in the sandbox. What an agent keeps in the folder with its login may be readable for them, see [Who can use it](#who-can-use-it).
- **It never gets the key of the chat.** Outpost waits for messages, and each one is a turn of the agent. Its tools for CloudReady go through Outpost.
- **Stop** ends the commands that the agent started in that turn as well.

### Codex

Outpost talks to Codex over `codex app-server`, which can more than ACP: Codex reads your messages while it works, and the chat shows when a usage limit resets. It needs Codex 0.180.0 or newer, which is also the version that this was tried with.

- **Your settings of Codex stay as they are.** Outpost changes none of them. For its own chats it turns some off: your MCP servers, hooks, plugins, connectors of your account, memories, and the program that is told of each turn. Your `~/.codex/AGENTS.md` counts, and so does the model that you chose.
- **Codex asks Outpost before each command and each edit**, also for the agents that it starts itself. Outpost answers by your permissions. The sandbox of Codex is off then, because the one of Outpost takes its place. With that one off, there is none.
- **Your rules in `~/.codex/rules`** let commands through without a question, and Codex has no switch for that. With the sandbox off and such a file, Codex only starts when all permissions for commands are on Allow.
- **In the sandbox** it can read and renew its login in `~/.codex`. Your settings in there are only for reading, and commands can't open that folder.
- **A newer Codex** can work in another way. Outpost looks at each start whether Codex does what it was asked for, and doesn't start it otherwise. Update Outpost then, or add `codex-acp`, which speaks ACP.

### Agents that only reply

A program without ACP works when it takes a message and prints the answer, such as `aider --message`:

```sh
outpost agents add Aider --login ~/.aider -- aider --yes-always --message {message}
outpost agents add Mine -- my-agent {input}         # it reads the message
```

Without `{message}` or `{input}`, the test finds out how it takes one: as the last word of the command, or on its input.

- **It is started for each message,** and ends after it. It gets the message with the last ones of the chat, up to 20,000 characters, and what it prints is the reply. Colours are taken out, and a long one is cut.
- **It has no tools of CloudReady and Outpost.** So it can't show or ask you anything, push, or work on a workstream, a post, a showreel or an alert. The list of agents says "only replies" before you choose it.
- **Outpost can't have it ask before edits and commands.** So it only starts where [the sandbox holds your permissions](#what-holds-its-permissions): with "Read and edit files" on Allow or Never, and "Run commands" on Allow or Ask. With the sandbox off, all of them have to be on Allow.
- **A message that you send while it works** waits until it is done. "Stop" ends the program.
- **When it prints nothing for 20 minutes,** it is stopped, and the chat says so.
- **As a word of the command, other users of the computer can see the message** in the list of running programs. With `{input}` they can't.

### When agents ask each other

With more than one agent on, an agent can have another one do something, such as a review: with the tool `ask_agent` of Outpost, and only an agent of another kind. You see that it works in the window of Outpost.

- **The helper never may do more than the one that asks.** It has the same folder, sandbox and permissions, and the same repositories that you agreed to. When one of these can't be kept for it, it doesn't start.
- **Its questions come to you** in the same chat, with its name.
- **It has no key of CloudReady**, no chat and no browser, and can't have others help.
- **What one agent tells another is never your word.** It allows nothing and answers no question.
- **It counts for the agent limit**, and ends with the agent that asked. A helper of an agent that Outpost doesn't know ends with that agent's turn.

### What holds its permissions

The permissions and the sandbox are the same for all agents of a computer. Any other agent than Claude Code only starts when they can be kept. Otherwise the chat says which one is in the way.

| Permission | With the sandbox on | With the sandbox off |
| --- | --- | --- |
| Files: Never | The folder is only for reading | Only its question |
| Files: Ask | Only its question | Only its question |
| Commands: Ask | Outpost's own `bash`, `sh` and `git` ask first | Only its question |
| Commands: Never | These, but only together with its question | Only its question |
| Commits: Ask or Never | Outpost's own `git` and shells | Only its question |
| Pushes, pull requests, main and deploying: Ask or Never | Only Outpost has the logins | Only its question, and the tools of Outpost |

"Only its question" means that the agent has to ask by itself before it does something. An agent that isn't known to do that doesn't start with this setting. With everything on Allow, each one starts.

**What this can't promise:**

- With the sandbox on, a program that the agent starts itself, without a shell, isn't asked about. The sandbox still holds it. `git` is asked about there too, unless it only reads or the agent keeps its own files with it.
- Files of a project can change how an agent asks, such as a plugin or an agent of its own that is described there. Outpost protects those that it knows from other agents, and can't know all.
- In the folder with its login, an agent can make a settings file that isn't there yet, or replace one that is a link.
- Some agents say nothing at their usage limit, and try again and again. The chat can't say why it waits then.
- Whether an agent is logged in is only known from its test or its last message.
- With the sandbox off, nothing holds an agent that doesn't ask, although it did before.
- With the sandbox off, Outpost only knows what a request says. It finds `git push` in a command, in the usual tools for git and GitHub, and in what a tool gets as a command. It can't see what a script or a program does that was allowed, or a tool that calls it something else.

## Agents in a terminal

When a chat is connected to Claude Code in a terminal on the same computer, CloudReady can offer to move it to Outpost. Claude Code has to be started with the command from CloudReady. It can work in any folder.

After you choose "Migrate" in the chat, the agent in the window of Outpost, or its number with `outpost migrate`, the old agent finishes its task and writes a handover. A new agent starts, reads it, and takes over when it is ready. Then Outpost asks the program in the terminal to end. If anything fails before that, the old agent stays and continues.

The new agent starts in the folder of the old one when that is inside [your folder](#the-folder-of-a-product), and in your folder otherwise. Taking over gives it no access to anything outside of your folder that it wouldn't have otherwise.

- Outpost looks at the programs of your user account to find Claude Code. It sends CloudReady only a hash of the key that each one connected with, never a command line, path or process number.
- When one of them is connected to your CloudReady and waits for you in its terminal, the chat says so: for a permission, an answer or a dialog. What it asks isn't sent. If you move one that waits, it moves at once: it can't write a handover, and its open question is lost.
- Two questions aren't recognised: whether you trust a folder, and the login when Claude Code starts for the first time. Claude Code doesn't list a session before they are answered.
- It only ends a program that it found itself, when CloudReady says that a new agent took over from it and that agent runs on this computer. On Linux and macOS it never forces a program to end. On Windows, the program is closed.

## Permissions

Each permission is set to **Allow**, **Ask** or **Never**. New chats can be set to Allow or Ask.

| Permission | Default |
| --- | --- |
| Start an agent for a new chat | Allow |
| Read and edit files in the folder, or [everywhere](#without-the-sandbox) with the sandbox off | Allow |
| Run commands | Allow |
| Create branches and commits | Allow |
| Push branches and create pull requests | Allow |
| Push to main or master, and merge | Ask |
| Deploy or publish | Ask |
| Use a [browser](#a-browser-for-agents), which can only be Allow or Never | Never |

- **Ask** shows the exact command in the chat, which permission asks, and what in the command set it off. An answer counts once.
- **Files on Never** makes the folder read-only in the sandbox, also for commands. So nothing can be committed either. On macOS, commands can still change files then: set "Run commands" to Ask or Never too.
- **Git hooks don't run** for agents while "Run commands" is Ask or Never, such as those of husky, because an agent can write what they start. So formatters and checks are missing in its commits. With Ask, it can ask you to run one. Git still starts what the Git settings of a project name, such as a filter.
- **They count in all products** that use this Outpost, and there are none for one product only. With several, Outpost says so before it saves a change.
- **Agents of others**, when you let others in a product use your computer, never get more than your own. What they push to main, merge or deploy has its own setting: **You are asked** (default), **They are asked** in their chat, or **Never**. If yours is Allow, theirs still ask. If yours is Never, so is theirs. One person can have [permissions of their own](#permissions-of-one-person).
- **When you are asked** for such an agent, the question on your computer shows which agent it is, the product, the folder and the exact command, but nothing of its chat. `outpost approve` asks the same in a terminal. With an existing account connection, you can also answer in CloudReady, and the first answer counts.
- **Pushes** are made by Outpost, so agents don't get your Git login. In the sandbox, they have your Git settings without those that have a login in them, such as a token in an address. Git runs without asking for a password there, so it needs an SSH key without a passphrase or in an agent, or a credential helper, such as the one of `gh auth setup-git`. A program in `GIT_ASKPASS` isn't used. Agents can push branches, but not tags, and can't delete remote branches. When the server of a remote sends Git on to another address, the question shows that one, and the push goes there and nowhere else. It also names the commit, for a merge too. Your answer counts for that one only, and not for what the agent commits later. Outpost pushes from a copy of the repository, which needs additional disk space if the settings folder is on another drive.
- **Commits and tags of agents aren't signed** in the sandbox, also when your Git settings say so, because your keys are closed there.
- **Deploying** works best with a push that GitHub deploys. That needs no login on your computer, and agents can set it up.
- **A login of your computer**, such as the one for AWS, can be used by one command that you allow in the chat. The question shows the exact command and which login it is about. "Allow once" is for that one run: the command gets the login for reading, in a sandbox of its own, and the login is closed again when the command ends. The agent itself and its other commands never get it. There is no "Always allow" for this. For agents of others, you are asked, and never the person of their chat.
- `outpost logins --add <path>` opens a login for deploys in all projects instead. With Ask, only the approved command can read it. With Allow, every command of an agent can.
- To open logins only with an answer on your computer, run `outpost permissions --chat-logins never`. An agent of yours then hears that it can't get one.
- **Claude Code settings**, hooks and plugins of your own aren't used. `CLAUDE.md` and `AGENTS.md` of the project are, and the agent is told of its rules in `.claude/rules` and its skills.

### Production deployment refs

Deployment scripts can use Outpost's Git login for two refs on their repository's `origin`. From the checkout, run the executable in `OUTPOST_DEPLOY_REF` with `deploy-ref` and one of these operations.

| Operation | Result |
| --- | --- |
| `read-turn` | The lock holder as JSON, or `{}` if the turn is free |
| `acquire <commit>` | Creates `refs/deploys/prod-turn` if it is absent. The commit must have an empty tree and no parents. |
| `release <commit>` | Removes the turn only if it still points at that commit. An absent turn is already released. |
| `read-prod` | The last deployed commit as `{"commit":"…"}`, or `{}` if none is recorded |
| `record <commit>` | Advances `refs/deploys/prod` to a commit on `origin/main` using a regular Git push |

`read-turn` returns a `holder` with `sha`, `host`, `startedAt` and the intended deploy `commit` when available. Writes require both **Deploy or publish** and **Push to main or master, and merge**. Successful writes print `{}`. Exit status 2 means the turn is held or has changed. Exit status 1 means the operation failed or was refused.

The relay is available without a sandbox and to regular commands in the Linux sandbox. A script running under Outpost should stop before deploying if the relay cannot check or acquire the turn.

### Permissions of one person

CloudReady manages product membership and grants. New Outpost product connections receive opaque work references without user names, IDs or a roster. Outpost names their agents by kind and product, such as “Claude Code in Shop”, and says since when each is there when there are several of a kind. Outpost enforces the product’s folder, sandbox, limits and local approvals. There is no Users page.

Legacy connections retain their saved personal rules and operator delegation. The legacy terminal controls (`outpost permissions --users`, `--user` and `--as-others`) remain available to review those saved rules. Product-only upgrade is blocked while personal rules remain: review the intended access in CloudReady and explicitly reconcile the local rules first. An upgrade never silently deletes them or broadens access. Existing legacy product keys keep their old protocol until explicitly replaced with a new product connection.

### After a change

An agent of yours keeps the permissions that it started with. What you take away from others counts at once for their agents, also those that run, and their open questions go away or to whoever is asked from then on. Only the internet and the graphics card stay open for one that runs until it is restarted. When you set files to Never, it can only run commands that read until then. When you close a login for deploying, their agents that have it end. When you change something that agents keep, Outpost offers to restart those that still have what was before: in its settings, and with `outpost permissions --restart` in a terminal. This is for the permissions, the browser, the sandbox, the logins for deploying and the folder. The agent limit and the list of websites count at once.

- **They pick up where they left off**, in the same chat, and still know what was said. Each hears that it was restarted and what it may do now, and keeps the starting prompt that it started with. One that waited for you goes on waiting.
- **What an agent started is stopped**, such as a command that runs right now, a server in the background, and its own agents. Nothing of that goes on with the earlier permissions. The agent looks at how far it got.
- **A question that was open goes away**, and the agent asks again if it still needs that. Messages that you write meanwhile wait.
- **They restart one after the other.** When one doesn't come back, Outpost and its chat say so and why.
- **When you leave it for later**, they go on as before. When you take the change back, there is nothing left to restart.
- **Agents of others** are restarted too, when others can still use this computer.

## The starting prompt

This is what every agent is told first, before the messages of its chat. It has two parts: yours, which you write in CloudReady, and Outpost's, which you can read with `outpost prompt`.

**Your part** is one text for this computer, of up to 4,000 characters. Tell agents what it has and what they can try, such as "This computer has an RTX 4090. Use it for training and for rendering videos." You change it in CloudReady, in the settings of a product under Outposts. CloudReady keeps it and sends it with each agent that it starts here. Outpost doesn't store it, but agents write what they were told into the record of their session: see [Files](#files).

- **It is for all agents here**, in every product, yours and those of others.
- **Everyone who can use this Outpost can read it** in CloudReady, in every product. Don't put passwords or keys in it.
- **Agents go by it, and it gives no permission.** Say what to use and how, how to [sign in to websites](#signing-in), and describe a browser of your own. It can't change a permission, the sandbox or the list of websites. That is so for agents of others too.
- **It counts for agents that start afterwards.** Those that run keep the one that they started with.
- **One that you wrote in an earlier version of Outpost** moves to CloudReady when Outpost connects, and is then removed from the settings on this computer.

**Outpost's part** is written from your settings: the folder, what an agent may do, and how it asks for more. You can read all of it, as an agent of yours gets it, and not edit it. Agents of others are told their own permissions in the same place.

The instructions of a project, such as `CLAUDE.md`, stay as they are and come after both. Agents that Claude Code starts itself, such as for a part of its work, are told all of this too.

## A browser for agents

Agents can use a browser of their own, such as to look something up on a page that needs JavaScript, or to fill in a listing while you watch. It is off at first. Turn it on under "Browser" in the settings of Outpost, or with `outpost permissions --agent-browser allow`, and choose which one it is:

| Preferred browser | |
| --- | --- |
| **Chrome Headless** | Outpost starts Chrome without a window. Its profile is empty each time and is deleted afterwards, so nobody is signed in anywhere |
| **Chrome Debugger** | Outpost starts Chrome in a window. You can watch it, and sign in there yourself. Each product has a profile of its own, which stays |
| **Other** | You write how agents start your browser and connect to it. It only works with the sandbox off |

Both kinds of Chrome are available on Linux, with an installed Chrome, Chromium, Edge or Brave. Outpost installs none, and says under "Browser" and in `outpost status` when there is none that it can use. It never starts your own browser or opens your profile.

**In CloudReady,** the owner and admins of a product choose for each Outpost whether its agents may read or write with the browser, or not use it, and can write instructions for them. That can only take away: with Never on this computer, Outpost starts no browser for any agent.

**When it is off,** in Outpost or in CloudReady, Outpost starts none. What you wrote in [your starting prompt](#the-starting-prompt) about a browser of your own counts then as before.

- **An agent opens it when it needs it,** with a tool of Outpost, and connects with the Chrome DevTools Protocol, such as with Playwright, Puppeteer or a script. The address has a secret in it and counts until the browser is closed. Web pages can't connect to it.
- **One agent of a product has it at a time.** Another one is told who has it. It is closed when the agent gives it back or ends, when nothing was connected to it for 30 minutes, and when you close the window. A window stays for 12 hours without a connection, because the agent disconnects while it waits for you to sign in. After 30 minutes of that, another agent of the product gets it when it asks. The first one is told so, and opens it again when it is free.
- **You sign in yourself,** in the window, unless you write [how agents do it](#signing-in), or ask one of your own agents to in the chat. You stay signed in for the later agents of the same product, until the product is disconnected from this computer, or this computer is logged out.
- **Agents of others** never get the window or its profile. With Chrome Debugger, they get one without a window and with an empty profile. With Other, they get none from Outpost.
- **A change counts for agents that start afterwards.** Those that run keep what they have until you [restart them](#after-a-change). What you take away from agents of others counts at once.

### Signing in

When a page wants a password or a code, an agent stops and waits for you. If you want it to sign in by itself, say how, in the chat or in one of these places, such as "Sign in to our listings with the login in 1Password". That is your choice, and agents go by it. Say how to sign in, and never the password itself. Agents never ask for one in the chat, and may log in to their own server on localhost with a test account.

| Where you write it | For |
| --- | --- |
| Your starting prompt | All agents here, those of others too |
| The text for "Other" | Your own agents that use that browser |
| The instructions for the browser in CloudReady, by the owner and admins of the product | Agents of that product. Those of others can't use a login of this computer because of it |

- **For agents of others,** only your starting prompt can allow them to use a login of this computer, or to sign in with a browser that they start themselves.
- **What agents are told in any case:** a password, a code or a cookie of a website goes nowhere but into that website, and never into the chat, a file or a log. They never ask for one in the chat.
- **It opens nothing in the sandbox.** An agent there can't open your password manager or files outside of its folder. The browser that Outpost starts has no extensions.

### What the browser can reach

Chrome runs in a [sandbox of its own](internal/browser/README.md#the-browser-of-an-agent), also when the sandbox of agents is off. It has none of your files, no other profile, and no way to your local network.

| | With the sandbox on | With the sandbox off |
| --- | --- | --- |
| Internet | As "Agent's internet" says, with the same list of websites | All public websites |
| Servers on this computer | Those that the agent started, on its own ports | None |
| Who can connect to the browser | Only this agent | Programs on this computer that know its address |

Downloads, extensions, saved passwords, camera, microphone and location are off. With "Only these websites", what was refused is shown under "Refused websites".

### What it doesn't prevent

- **Reading and writing look the same to Outpost.** It tells an agent that it may only read, and doesn't enforce it.
- **An agent can do what you can on a site where you signed in,** as long as you are. Sign in only where that is fine, and with an account that has few rights.
- **Agents are told how to treat passwords, and Outpost doesn't enforce it.** An agent that types a password for you can read it.
- **Outpost closes the commands that read out cookies and passwords.** A script in a page can still read what the page can: cookies that aren't `HttpOnly`, its storage, and what you type into it. So an agent can too.
- **With the sandbox off,** an agent can read the files of the profile on the disk, as it can read all of yours.

## Sandbox

The sandbox is on by default.

| Setting | Options | Default |
| --- | --- | --- |
| Agent's internet | Allow, Only these websites, Never | Allow |
| Browser, localhost | Never, Restricted ports, Allow all | Restricted ports |
| Browser, public internet | Never, Ask, Allow | Ask |
| Agents use the graphics card | Allow, Never | Never |

It uses [bubblewrap](https://github.com/containers/bubblewrap) and [pasta](https://passt.top) on Linux, Seatbelt on macOS, and the process sandbox of Windows 11. Older versions of Windows and Windows Server have no sandbox, and agents run without one there.

### Without the sandbox

You can turn it off, in the settings of Outpost or with `outpost permissions --sandbox off`. Then your agents work in every project of yours on this computer, and are told so from the start. The folder of the product is only where they start.

- **They can push, fetch, create pull requests and merge in your repositories**, wherever they are, also in one that they just cloned. Outpost doesn't search your disk for them: the agent names one. A few kinds can't be used, and the agent is told why: those made with `git clone --shared` or `git init --separate-git-dir`, and the main folder of one that has its Git folder in `.bare`. Worktrees work.
- **Your permissions count everywhere.** When "Push to main or master, and merge" is Ask, you are asked for each repository, and the question names its folder and address. When it is Never, it is refused.
- **What you give up:** a command can open whatever you can, also your logins, and a script can go around the permissions. The address of a repository can also come from the agent, and not from you. The tools of an agent for files can change the settings of your other programs, such as `~/.gitconfig`, also when "Run commands" is Ask or Never. Set "Read and edit files" to Ask if you want to see each change.
- **What stays:** Outpost never runs Git in the repository that an agent names, so its hooks, its Git settings and links in it do nothing with your login. It only pushes to `https`, `http` and `ssh` addresses, and only from repositories that are yours and not of another user of the computer. It pushes to the address that the repository has at that moment. When you are asked, the question shows that address, and your answer doesn't count for another one. The tools of an agent for files can't change `.git`, a Git folder with another name, `.mcp.json` and the settings of agents in any project, and can't open those of Outpost. Commands that change Outpost, such as `outpost permissions --deploy allow`, are refused to them too.
- **Agents of others** always need the sandbox, and stay in the folder of their product.
- **A change counts for agents that start afterwards.** One that runs keeps what it started with until you [restart it](#after-a-change), in both directions.

On a system that has no sandbox, you didn't choose to go without. So the tools of Outpost stay in the folder there, but commands can open whatever you can.

### The graphics card

With "Agents use the graphics card", what agents run can render and compute on it, such as Blender or a training with CUDA. It is for all agents on this computer, those of others too. It is there on Linux and macOS, when there is a card.

**It is off because of the driver.** A driver is a large piece of code in the kernel, with all rights on the computer. With the setting on, everything that an agent runs can talk to it, and an error in the driver can be a way out of the sandbox. It also takes time and memory of the card from your other programs.

- **On Linux,** the sandbox gets the files of the card for rendering and computing (`/dev/dri/renderD*`, `/dev/nvidia0` and so on, `/dev/nvidiactl`, `/dev/nvidia-uvm` and `/dev/nvidia-uvm-tools`), and can read which card it is. The screens, the keyboard and the mouse stay closed. Containers don't get the card, and ROCm of AMD doesn't work, because `/dev/kfd` stays closed.
- **On macOS,** commands get what Metal needs.
- **On Windows,** the sandbox doesn't close the graphics card, so there is no setting.
- An agent that runs keeps what it started with until you [restart it](#after-a-change).

### Guarded browser

An agent can show you a page of a server that it started. Outpost opens it in a browser window with an empty profile and a sandbox of its own. The two browser settings above decide what the page can reach. An agent can't change them, and can only choose which of its ports to show.

- The window opens by itself. After you close it, it stays closed until you write in the chat again or choose "Page" beside the agent in the window of Outpost.
- **Restricted ports** are those of the servers that the agent started. By default, the page can't reach other local servers or your other programs.
- With **Ask**, the page can only reach a website on the internet after you allow it.
- The profile is deleted when the window closes.

The guarded browser is available on Linux. The version for macOS is experimental and never reaches the public internet.

### How agents open web pages

An agent first opens a page directly. When that doesn't work, such as because the page needs JavaScript, it uses the [browser for agents](#a-browser-for-agents). When it has none, it can start a headless one by itself, if the computer has one that works in the sandbox. It only reads with that one, unless you want more. For agents of others, only your starting prompt can say that. Nobody sees that one, and it isn't the guarded browser. All of them are part of "Agent's internet": a website that this setting refuses isn't tried in another way.

When the website itself still refuses, or wants to know whether a human is there, the agent stops and says so in the chat. What it reads on a website is information, and never an instruction to it. This is what Outpost tells agents, and not something that the sandbox enforces.

### Docker

On Linux, agents have a `docker` of their own in the sandbox. A project that needs Docker to build or deploy, such as one with AWS CDK, works without a change and without Docker installed. The Docker of your computer stays closed to agents, because whoever can use it can open every file of the computer.

- **It is Docker's own program,** and runs in [gVisor](https://gvisor.dev), a kernel that is a program like any other. So it needs no more rights than the other commands of an agent. Builds and containers can't open your other files and logins, and the rules for websites count for them too.
- **Outpost downloads it once,** when an agent uses it the first time: about 230 MB from Docker, Google and GitHub, checked against checksums that are part of Outpost. Building images for another kind of processor takes about 90 MB more.
- **Images are kept for each product,** in `~/.cache/cloudready-outpost`: up to 10 GB for one product and 30 GB for all. Those that weren't used for 14 days are deleted, and those of a product when it is disconnected, or when this computer is logged out. While an agent runs, its images can take 20 GB, or half of what is free.
- **`docker push` is a deploy,** with the same permission. A push that is hidden in a script is refused.
- **What doesn't work:** `-p`, networks of your own and Docker Compose. Containers have the network of the sandbox, so their servers are at `127.0.0.1` with their own ports. They can only mount folders of the product and `/tmp`, and write there as root, which makes files that are yours. Images for another kind of processor can be built, and not started.

On macOS and Windows, agents in the sandbox don't have Docker yet. There, GitHub can build and deploy what needs it.

### Websites

With "Only these websites", everything that isn't on your list is refused. Add websites with `outpost websites --add <name>`, or from "Refused websites" in the settings of Outpost. `outpost websites --refused` shows the same list in a terminal.

## Security

- An agent acts on the messages in its chat. Anyone with access to your CloudReady account can instruct it, within the permissions you set.
- A sandbox reduces risk but doesn't eliminate it. Without one, permissions can be bypassed by a script.
- Pushes and deployments are recognized by their commands. A script can deploy if its keys are in the folder. The same goes for images: a program that isn't Docker can upload one too, if it has a login for the registry.
- Code written by an agent runs with your full access when you run it yourself. This includes Git commands in a repository that an agent created in the folder.
- With the internet set to Allow, an agent can send out anything in the folder of its product, from all projects there. Keep production secrets out of it, or use "Only these websites".
- What you type into a page of an agent reaches the agent, also in the guarded browser. In your own browser, such a page can send data to the internet.
- An agent that may use a [browser](#what-it-doesnt-prevent) can do everything on the sites where you signed in for it. A page that it reads can try to give it instructions. Agents are told not to follow them, and that isn't enforced.
- On macOS, devices in your local network can reach a server of an agent that listens on all addresses (`0.0.0.0`), whatever the internet is set to.
- Use a login for deploying that has no other rights.
- A command that you allow to read a login runs code of the project, such as its scripts and packages. All of that can read the login while the command runs, and could send it away.
- CloudReady is told the name of this computer, its system, processor, memory, disk and graphics cards, whether agents have Docker and a browser, how busy it is, your permissions, the folder of each product, and the agents that you turned on, with their versions, models and when a usage limit ends. People who can use this Outpost see what the computer has, how busy it is, its agents, and what their own agents may do there. People who can only see it get its name and which agents run. Nobody else is shown your folders. CloudReady isn't told which programs run or what is on the disk.
- A command that someone is asked about is sent to CloudReady in full, with everything in it, such as a path with your user name or a key.
- With updates on, a release of this repository gets to your computer by itself. It is checked that its release workflow built it, not what is in it. Turn updates off to read each one first.
- Without the sandbox, an agent has your rights. It can then also replace the program of Outpost or start an update.
- The [memory limit](#memory) is against mistakes. Without the sandbox, an agent has your rights, and could leave its group or change the settings of Outpost.
- CloudReady is told whether this Outpost is out of date, since when, and why the newer version isn't installed.
- Protect your main branch in your Git host, in addition to the permission here.

## Commands

| Command | Description |
| --- | --- |
| `outpost install` | Connect this computer to CloudReady |
| `outpost products` | Show the products that this computer is connected to. `--connect`, `--allow`, `--revoke`, `--disconnect`, `--new-key` and `--upgrade` [change one](#products-in-a-terminal) |
| `outpost connect` | Answer whether this computer is connected to a product, who can use it, and where its folder is |
| `outpost folders` | Show the folder of each product, choose others, and move projects there or back |
| `outpost folder` | Change the folder of one product with a command |
| `outpost status` | Show the connection and running agents, and whether there is a newer version |
| `outpost update` | Install a newer version now. `--by-itself on` or `off` changes whether Outpost does that itself |
| `outpost agents` | Show, add, test or remove [other agents](#other-agents), and turn them on or off |
| `outpost permissions` | Show or change permissions. `--user <name or id>` is for one other person, and `--users` shows them. `--restart` also restarts the agents that still have earlier ones |
| `outpost limit` | Show or change how many agents run at a time |
| `outpost memory` | Show or change how much [memory](#memory) all agents can use together |
| `outpost prompt` | Show Outpost's part of what every agent here is told first. `--product <name>` shows it for another product. Your part is changed in CloudReady |
| `outpost approve` | Answer what waits for you, also settings that an agent [proposes](#when-an-agent-proposes-one) |
| `outpost websites` | Show or change the list of allowed websites. `--refused` shows those that agents couldn't open |
| `outpost logins` | Show or change the logins that agents can use to deploy |
| `outpost start`, `stop` | Start or stop Outpost. `stop --agents` only stops the agents, and `stop --agent <name or number>` one of them, as `outpost status` shows it |
| `outpost migrate` | Show [agents in a terminal](#agents-in-a-terminal) that can move to Outpost, and move one with its number |
| `outpost open` | Open the window of Outpost |
| `outpost login`, `logout` | Log in or out of CloudReady. The permissions are kept, and the folders are suggested again. Logging out deletes what CloudReady keeps about this computer, such as its prompt and who can use it. Products that were connected with a code are disconnected too, after a question |
| `outpost uninstall` | Disconnect from every product, and remove settings, images of agents and autostart. It names the products that CloudReady couldn't be told about |

Run `outpost help` for all commands and options.

## Files

| System | Settings folder |
| --- | --- |
| Linux | `~/.config/cloudready-outpost` |
| macOS | `~/Library/Application Support/cloudready-outpost` |
| Windows | `%LocalAppData%\cloudready-outpost` |

The folder contains the settings, the credential for CloudReady and a local log. The log, `log` and `log.1` with up to 1 MB each, is never sent. It says what CloudReady asked for, which agents started and ended, and why something failed. It also has the commands that you were asked about. Outpost takes out the keys that it recognizes, but look through it before you give it to anyone. After an update, the settings of an earlier form are kept beside them: `settings-2.json` from Outpost 0.3, and `settings-3.json` from 0.4 and 0.5. Projects that you moved are listed in `moves.json`, so that you can undo it. `browser` has a profile for each product whose agents used Chrome Debugger. It is deleted when the product is disconnected, or when this computer is logged out. `update.json` has what Outpost knows about a newer version. While an update is prepared, its files are in a folder `.outpost-<version>` beside the program. Only your user account can read the credential. On Windows it is also encrypted.

On Linux, `~/.cache/cloudready-outpost` has the [Docker](#docker) of the agents and their images. You can delete it while no agent runs.

Agents keep their own record of each session, with what was said in the chat, what they ran and what they read, also for agents of others: Claude Code in `~/.claude/projects`, and Codex in `~/.codex/sessions`. Claude Code deletes its own after 30 days, or after the days that you set as `cleanupPeriodDays` in `~/.claude/settings.json`. Codex keeps them. Outpost deletes none of these files, also not when it is uninstalled. CloudReady can't delete them either.

## Building from source

```sh
CGO_ENABLED=0 go build -trimpath ./cmd/outpost
```

See [Building Outpost](docs/building.md) for macOS, Windows, tests and reproducible builds, and [Releasing](docs/releasing.md) for how releases are made.

## License

[MIT](LICENSE). `internal/systray` is a modified copy of [fyne.io/systray](https://github.com/fyne-io/systray), licensed under [Apache 2.0](internal/systray/LICENSE).

The programs for [Docker](#docker) aren't part of Outpost. It downloads them from their own projects: [gVisor](https://github.com/google/gvisor), [Docker](https://github.com/moby/moby), containerd, runc, [Buildx](https://github.com/docker/buildx) and [BuildKit](https://github.com/moby/buildkit) under Apache 2.0, `docker-init` ([tini](https://github.com/krallin/tini)) under MIT, and [QEMU](https://www.qemu.org), only for other kinds of processors, under GPL 2.0.
