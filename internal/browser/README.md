# browser

Starts browsers with a sandbox of their own, for two things:

- **The window** shows a page of an agent to the person. The agent can only give the number of one of its ports.
- **[The browser of an agent](#the-browser-of-an-agent)** is one that the agent uses itself, over the Chrome DevTools Protocol.

Both use an installed Google Chrome, Chromium, Microsoft Edge or Brave. The person's own browser and profile aren't touched.

| The window | Linux | macOS | Windows |
| --- | --- | --- | --- |
| Implementation | bubblewrap | Seatbelt | Not available |
| Network of the window | None. A gate on a Unix socket is the only way out | One port of localhost, where the gate is | |
| Sandbox of the browser for its pages | On | Off, because it can't run inside of Seatbelt | |
| Public internet | Never, Ask or Allow | Never | |
| Page can be opened in another browser | Only with the agent's internet set to Allow | Yes | |

The macOS implementation is experimental.

## The gate

The gate runs outside of the sandbox and decides about each connection.

- **Localhost:** the ports of the agent, all ports, or none, as set with `browser-localhost`. Ports of other agents are refused.
- **Websites:** none, those that the person allows in the chat, or all, as set with `browser-internet`. An answer counts until the window closes. After five refusals, no more questions are asked. The checks are those of [filter](../filter/README.md).

**Links to other programs**, such as `mailto`, `tel`, `ssh` and unknown ones, are closed. Only `http` and `https` pages open. On Linux the programs of the computer aren't in the sandbox, and neither is the session bus.

Fetches, forms, links, redirects, popups, WebSocket, WebRTC, DNS prefetching, downloads and service workers all end there or have no network.

## The window

- One window per agent. Showing a page again loads it again, at most every five seconds.
- It opens without taking the keyboard.
- After it was closed, an agent can open it again only when the person has written in the chat. "Page" in the window of Outpost, or "Open page" in its menu, always opens it.
- It closes with its agent. The profile is deleted when it closes. On Linux it is only kept in memory.
- Its frame is blue, so that it can be told apart. Edge and Brave may ignore that.

## The screen on Linux

- **X11:** the window connects through a relay as an untrusted client, so it can't see other windows or type into them. This needs `xauth` and the X11 SECURITY extension. Without them, no window opens.
- **Wayland:** a relay only passes on the interfaces that a window needs. Screenshots, virtual keyboards, clipboard managers and activation aren't among them.

## The browser of an agent

`NewForAgent` makes it, and `Open` starts it. It has the sandbox, the gate and the policies of the window, and is only there on Linux. `LacksForAgents` says what a system lacks.

| | Headless | In a window |
| --- | --- | --- |
| Screen | None in the sandbox | Through the relay |
| Profile | Empty, in memory | One folder for each product, the only one of the computer that the browser can write to |
| Websites | `AgentConfig.Sites`, checked by [filter](../filter/README.md). Nobody is asked | The same |
| Localhost | Only the ports of the agent, when it has a sandbox | The same |

### The way to it

```
agent ── 127.0.0.1:48125 in its sandbox ── Unix socket ── Outpost ── pipe ── Chrome in its sandbox
```

Chrome has no debugging port. It speaks over a pipe with Outpost, which speaks WebSocket with the agent. In the sandbox of the agent, the port leads through a Unix socket, and nothing is open on the computer. Without that sandbox, Outpost listens on a port of `127.0.0.1`.

- **The address has a secret in it,** a new one each time that the browser starts. Without it, every answer is 404.
- **`Host` has to be `127.0.0.1` or `localhost`** with the port, and an `Origin` of a web page is refused. So neither a page in some browser nor a name that leads to this computer can connect.
- `/json/version`, `/json/list`, `/devtools/browser` and `/devtools/page/<id>` are there below the secret, for clients that look for them. A client of one page is disconnected when that page is gone.
- Each client has a session of its own, and can't use those of another.
- There are at most 32 clients, and a message of one has at most 32 MB. What they didn't read yet and what they sent half has at most 256 MB together. Above that, the client with the most is dropped, and the others go on.

### What is passed on

[`rules.go`](rules.go) has a list of what is open. All else is refused with a reason, also what a later Chrome adds.

| Open | Closed |
| --- | --- |
| Everything about a page: scripts, input, screenshots, requests | Every command about cookies, and cookies in the headers that `Network` and `Fetch` show |
| Pages, frames and workers | Pages of the browser itself, such as its settings, and everything that isn't a page. A client doesn't hear of them |
| Addresses with `http`, `https`, `about`, `data` and `blob` | `file`, `chrome`, `devtools`, `view-source` and others |
| Files for a form as their content, set by a script | Files for a form by their path |
| | Closing, crashing and tracing the browser, its permissions, certificates, extensions and passkeys, and what it knows about the computer |

`Browser.setDownloadBehavior` gets an answer and does nothing, because clients call it at each start. A policy blocks all downloads.

These rules are for what is in the profile. Files and the network are closed by the sandbox and the gate, whatever is passed on.

### Its end

It ends when the agent gives it back, ends or may not use it any more, when no client was connected for 30 minutes (12 hours for a window, because an agent waits there for the person), and when the person closes the window. A profile that stays is written to the disk first.

When another agent of the product asks for a window, `Yield` closes it after 30 minutes without a client. With a client, or with one that is about to connect, it stays.

## Ubuntu

Ubuntu restricts sandboxes with AppArmor. The profile that [sandbox](../sandbox/README.md) suggests also covers the window and the sandbox of the browser in it. Without the profile, no window opens. The browser is never started without its own sandbox on Linux.

The package `chromium` of Ubuntu is the Snap version, so Google Chrome is needed there. `outpost status` lists what the window lacks, with the commands to install it.

## Limitations

- What the person types into the page reaches the agent, because it is the agent's page.
- With "Ask" or "Allow", allowed websites can receive data.
- Browsers from Snap or Flatpak aren't supported.
- There is no sound, camera, microphone, printing, graphics card or saved download. WebGL runs on the processor.
- On X11, text can be pasted into the window but not copied out of it.
- A page that breaks out of the browser stays in the sandbox of the window, but can read the clipboard. In the browser of an agent, it can also read the profile of the product.
- A script in a page reads what the page can, such as cookies that aren't `HttpOnly`. So an agent can too.
- On Wayland, "Open page" can't always bring an open window to the front.

## Tests

```sh
go test ./internal/browser
```

`TestNothingGetsOut` opens a page that tries to send data out in each of these ways, first in a browser without a sandbox, then in the window and in the browser of an agent, and counts what arrives. `TestAnAgentBrowses` in [claude](../claude) has an agent in its sandbox that uses one.

All tests that start a browser run in a sandbox of their own, without the network, the session bus, the home folder and the screen of the computer. Stand-ins for `xdg-open`, `gio` and the desktop portal write down what they are asked for. See `internal/fake/world_linux.go`.

The tests with a window require Linux, bubblewrap, xauth, Xvfb, D-Bus and one of the browsers, and are skipped otherwise. On Ubuntu they also need an AppArmor profile for `unshare`, which makes their sandbox. `.github/workflows/test.yml` has one.

| Variable | Description |
| --- | --- |
| `OUTPOST_TEST_TOOLS` | Folder with further programs, such as Xvfb |
| `OUTPOST_TEST_SCREEN` | Variables of another screen to use, such as `WAYLAND_DISPLAY=/tmp/x/wayland-0` |
| `OUTPOST_TEST_REQUIRE=1` | Fail instead of skipping |
