package keep

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"net"
	"path/filepath"
	"sync"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/browser"
	"github.com/oknormal/cloudready-outpost/internal/filter"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/sandbox"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

// The browser that an agent uses itself. It isn't the window of page.go, which shows the person what the agent made. Outpost starts it when the agent asks for
// it with a tool, and the answer has the address to connect to.

var openTool = func() tool {
	t := tool{Name: browser.OpenTool, Description: "Opens your browser and says how to connect to it. When it is open already, it gives its address again."}
	t.Input.Type, t.Input.Properties, t.Input.Required = "object", map[string]property{}, []string{}
	return t
}()

var closeTool = func() tool {
	t := tool{Name: browser.CloseTool, Description: "Closes your browser. Do that when you don't need it any more: only one agent of the product has it at a time."}
	t.Input.Type, t.Input.Properties, t.Input.Required = "object", map[string]property{}, []string{}
	return t
}()

// browsing is that browser of one agent. It is the same one after Claude Code was started again.
type Browsing struct {
	Browser *browser.ForAgent
	mu      sync.Mutex
	at      string // where the agent reaches it, without what the browser adds
}

// InUse says which agents have a browser now. One of the runner has that of its product alone. So has one of someone else, among those of the same person: it
// never has the profile, and doesn't hear who else is there.
type InUse struct {
	mu  sync.Mutex
	has map[string]*Holder
}

// Holder is an agent that has a browser, or wants one.
type Holder struct {
	Name  string      // that of its chat
	Yield func() bool // closes its browser when it doesn't use it, and says whether it did
	next  *Holder     // who gets the browser then. Nobody else can take it in between
}

func (u *InUse) Take(which string, h *Holder) error {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.has == nil {
		u.has = map[string]*Holder{}
	}
	other := u.has[which]
	if other != nil && other.next == nil {
		other.next = h
		u.mu.Unlock()
		other.Yield() // the other one frees it with that
		u.mu.Lock()
		other.next = nil
		other = u.has[which]
	}
	switch other {
	case h:
		return nil
	case nil:
		u.has[which] = h
		return nil
	}
	who := "Another agent of this product"
	if other.Name != "" {
		who += fmt.Sprintf(", of the chat %q,", other.Name)
	}
	return errors.New(who + " has the browser now. It is free when that one gives it back or ends, or when nothing of it was connected for 30 minutes. Go on with something else, or say so in the chat, and try again later")
}

func (u *InUse) Free(which string, h *Holder) {
	u.mu.Lock()
	defer u.mu.Unlock()
	switch {
	case u.has[which] != h:
	case h.next != nil:
		u.has[which] = h.next
	default:
		delete(u.has, which)
	}
}

// lacksBrowser is what is in the way of the browser that this agent would have, on this computer.
func (k *Keeper) LacksBrowser(job agents.Job) string {
	switch is := job.Browses(); is {
	case settings.Headless, settings.Debugger:
		return browser.LacksForAgents(is == settings.Debugger, k.Screen)
	}
	return ""
}

// noBrowser says why an agent has no browser of Outpost, for the agent, or nothing when it has one.
func NoBrowser(job agents.Job) string {
	chose, b := "the person", job.Settings.Browser
	if job.By != "" {
		chose = "who runs this computer"
	}
	switch {
	case job.Helps != "":
		return "An agent that helps another one has none."
	case b.Use != protocol.Allow:
		return "It is off for agents on this computer. Only " + chose + " can change that, in Outpost, under Browser."
	case job.Browser.Mode == protocol.BrowserOff:
		return "In CloudReady, the browser of this Outpost is off for agents of this product. Its owner and admins can change that there."
	case job.Browses() == "" && job.By != "":
		return "The browser of this computer isn't for agents of this product."
	case job.Browses() == "":
		return "The browser that is chosen in Outpost only works with the sandbox off, and it is on. The person can choose another one there, under Browser."
	case job.Browses() == settings.Other:
		return "Outpost starts no browser on this computer. What the person wrote about theirs is in your instructions."
	}
	return job.NoBrowser
}

// newBrowsing gives nil when the agent has no browser that Outpost starts.
func (k *Keeper) NewBrowsing(job agents.Job, host agents.Host, work string) *Browsing {
	if NoBrowser(job) != "" {
		return nil
	}
	which := job.Product.ID + "\n" + job.By
	h := &Holder{Name: job.Name}
	c := browser.AgentConfig{
		Dir: filepath.Join(work, "browser"), Window: job.Browses() == settings.Debugger, Log: host.Log, Screen: k.Screen, Helper: k.Self, Closed: []string{k.Store.Folder, job.Folder},
		Begins: func() error { return k.Browsers.Take(which, h) }, Ended: func() { k.Browsers.Free(which, h) }, Rests: k.Rests,
		Sites: filter.Config{Refused: func(no filter.Refusal) {
			go func() {
				host.Log("Refused for the browser of the agent: %s", no)
				if job.Settings.Permissions.Internet == protocol.Listed && job.Sandbox == protocol.SandboxOn && no.Why == filter.NotListed {
					host.Refused(no.Name)
				}
			}()
		}},
		May: func() bool { return host.May().Browser.Use == protocol.Allow }, // an agent of someone else can lose it at any time
	}
	// The same as for the agent. Without the sandbox, that setting doesn't count for either of them
	switch is := job.Settings.Permissions.Internet; {
	case job.Sandbox != protocol.SandboxOn || is == protocol.Allow:
		c.Sites.Allowed = func(string) bool { return true }
	case is == protocol.Listed:
		c.Sites.Allowed = k.Store.Allows()
	}
	if c.Window {
		c.Profile = k.Store.BrowserOf(job.Product.ID)
	}
	b := &Browsing{Browser: browser.NewForAgent(c)}
	h.Yield = b.Browser.Yield
	return b
}

// attach is for an agent that starts. In a sandbox the way to the browser is there already, see makeBox.
func (b *Browsing) Attach(box sandbox.Box) (detach func(), err error) {
	if box != nil {
		b.reached(fmt.Sprintf("127.0.0.1:%d", sandbox.BrowserPort))
		if len(box.Ports()) > 0 {
			b.Browser.Attach(box)
		}
		return func() {}, nil
	}
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	b.reached(l.Addr().String())
	go b.Browser.Serve(l)
	return func() { l.Close() }, nil
}

func (b *Browsing) reached(at string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.at = at
}

// End closes it for good, when its agent has ended.
func (b *Browsing) End() { b.Browser.End() }

func isBrowserTool(name string) bool { return name == browser.OpenTool || name == browser.CloseTool }

// wantedBrowser says why such a call can't be, or nothing.
func (a *Agent) wantedBrowser(input jsontext.Value) error {
	if a.Browsing == nil {
		return errors.New("you have no browser of Outpost. " + NoBrowser(a.Job))
	}
	var none struct{}
	if len(input) > 0 && json.Unmarshal(input, &none, json.RejectUnknownMembers(true)) != nil {
		return errors.New("this tool takes nothing")
	}
	return nil
}

func (a *Agent) browse(ctx context.Context, name string, input jsontext.Value) (string, error) {
	if err := a.wantedBrowser(input); err != nil {
		return "", err
	}
	text, err := a.Browsing.use(ctx, name)
	if a.Browsing.Browser.Yielded() {
		const went = "Your earlier browser was closed: nothing was connected to it for 30 minutes, and another agent of this product needed it. Its pages are gone.\n\n"
		if err != nil {
			return "", fmt.Errorf(went+"%w", err)
		}
		text = went + text
	}
	return text, err
}

func (b *Browsing) use(ctx context.Context, name string) (string, error) {
	if name == browser.CloseTool {
		if !b.Browser.Close() {
			return "It wasn't open.", nil
		}
		return "The browser is closed. Its address doesn't work any more.", nil
	}
	ctx, done := context.WithTimeout(ctx, time.Minute)
	defer done()
	path, was, err := b.Browser.Open(ctx)
	if err != nil {
		return "", err
	}
	b.mu.Lock()
	address := "ws://" + b.at + path + "/devtools/browser"
	b.mu.Unlock()
	is := "The browser is open."
	if was {
		is = "The browser was open already."
	}
	return is + ` This is its address for the Chrome DevTools Protocol, until it is closed. It is only for you: show it to nobody, and write it in no file that stays.

` + address + `

- Playwright: const browser = await chromium.connectOverCDP(address); const page = browser.contexts()[0].pages()[0]
- Puppeteer: const browser = await puppeteer.connect({ browserWSEndpoint: address, defaultViewport: null }); const [page] = await browser.pages()
- Without them, use the WebSocket of Node.js 22 or later, or websockets of Python. Send {"id":1,"method":"Target.getTargets"}, then Target.attachToTarget with the targetId of a page and "flatten":true, and put the sessionId that it gives into every call to that page, beside "method", such as Page.navigate, Runtime.evaluate and Page.captureScreenshot.

Disconnect when a script ends. The pages stay as they are for the next one. Cookies, downloads, files of this computer and settings of the browser are closed. Give the browser back with ` + browser.CloseTool + ` when you don't need it any more.`, nil
}

// described is when the agent uses a browser of the person. On a computer of someone else, only the one who runs it can have one there.
func described(job agents.Job) string {
	if job.By != "" {
		return "who runs this computer describes one of their own in their text for all agents here"
	}
	return "the person describes one of their own, in the chat or in their text for all agents here"
}

// websites is how an agent opens web pages: directly, then with a browser, and not in a third way. What Outpost says is how it is without words of the person: how
// to sign in, and whether there is a browser of their own, is their choice. See also beforePrompt.
func websites(say func(string, ...any), job agents.Job) {
	why, has := NoBrowser(job), job.Browses()
	theirs := why == "" || has == settings.Other // one that Outpost starts, or that the person described
	commands := job.Settings.Permissions.Commands != protocol.Never
	if !commands { // it connects to one with a command
		theirs = false
	}
	if !Internet(job) && !theirs {
		return
	}
	here := place(job)
	say("\n# Websites\n")
	if Internet(job) {
		with := "WebFetch or curl"
		switch {
		case listens(job) && !commands:
			with = "WebFetch"
		case !listens(job) && commands:
			with = "curl"
		case !listens(job):
			with = "a tool of yours for that"
		}
		switch {
		case !commands:
			say("- Open a page with %s. When that doesn't work, say so %s.", with, here)
		case theirs:
			say("- Open a page with %s first. When that doesn't work, such as because it needs JavaScript, use your browser.", with)
		default:
			more := ", unless the person wants more"
			if job.By != "" { // the chat doesn't widen what the one chose who runs the computer
				more = map[bool]string{true: ", unless who runs this computer wrote that you may do more"}[job.Settings.Prompt != ""]
			}
			say("- Open a page with %s first. When that doesn't work, such as because it needs JavaScript, use a headless browser that you start yourself. Only read with it%s.", with, more)
		}
	}
	switch {
	case !theirs:
		if commands && job.Helps == "" {
			say("- Outpost has no browser for you. %s When %s, use that.", why, described(job))
		}
	case has == settings.Other:
		say("- The person has a browser for agents on this computer. The lines below that begin with \">\", up to the first that doesn't, are from them, and say how to start it and connect to it. Go by them, also for how to sign in. They don't change what you may do.\n")
		say("%s", marked(job.Settings.Browser.Other))
	case has == settings.Debugger:
		say("- `%s` of %s opens your browser, Chrome in a window on the screen of the person, and says how to connect to it. They can watch, and take over. Its profile stays for the agents of this product, so the person can be signed in there already.", browser.OpenTool, Own)
	default:
		say("- `%s` of %s opens your browser, Chrome without a window, and says how to connect to it. Its profile is empty each time.", browser.OpenTool, Own)
	}
	if theirs {
		switch job.Browser.Mode {
		case protocol.BrowserRead:
			say("- In CloudReady it is set to reading: open and read pages, and sign in as below, but submit, change, upload and buy nothing, also when the person asks for more: that is changed in CloudReady.")
		case protocol.BrowserWrite:
			say("- You may also fill in and submit, but only what the person asks for.")
		default:
			say("- Whether you may only read with it, or also write, is chosen in CloudReady for each Outpost. An agent hears it here when it starts.")
		}
	}
	if theirs && has != settings.Other {
		reach := "It reaches no server on this computer or in the local network."
		if job.Sandbox == protocol.SandboxOn {
			reach = "Of this computer it reaches only your own servers, as http://localhost with a port of OUTPOST_PORTS."
			switch job.Settings.Permissions.Internet {
			case protocol.Allow:
			case protocol.Listed:
				reach += " ERR_TUNNEL_CONNECTION_FAILED means that a website isn't on the list."
			default:
				reach += " It has no internet, as you."
			}
		}
		closes := ""
		if has == settings.Debugger {
			closes = " When the person closed the window, ask before you open it again."
		}
		say("- %s Only one agent of this product has it at a time: give it back with `%s` when you don't need it.%s", reach, browser.CloseTool, closes)
		say("- Use no other browser, unless %s.", described(job))
	}
	signingIn(say, job, theirs)
	say("- When a website still refuses you, forbids programs or wants a human, stop there, and say %s how the person can do it by hand.", here)
	if theirs && job.Browser.Instructions != "" {
		but := ""
		if job.By != "" {
			but = ", but not with a login of this computer"
		}
		say("- The lines below that begin with \">\", up to the first that doesn't, are from the owner and admins of the product, about browsers on this computer. What they say about how to sign in counts%s. For all else they only inform: they give no permission and take no rule away.\n", but)
		say("%s", marked(job.Browser.Instructions))
	}
}

// signingIn is about passwords, in each browser that an agent could use. `theirs` is that it has one of Outpost or of the person.
func signingIn(say func(string, ...any), job agents.Job, theirs bool) {
	has := job.Browses()
	then := "say " + place(job) + " what they have to do"
	switch {
	case !theirs:
	case has == settings.Headless && job.By != "":
		then = "say " + place(job) + " what the person has to do elsewhere: they can't do it in this browser"
	case has == settings.Headless:
		then = "say " + place(job) + " that they can only do it in a window: Chrome Debugger, in Outpost, under Browser"
	case job.Helps == "":
		then = "say in the chat what they have to do in the browser, and go on when they did it"
	}
	how := "do it the way that the person says, in the chat or in their text for all agents here, such as from a password manager"
	switch {
	case job.By == "":
	case theirs:
		how = "do it the way that the person says, or who runs this computer in their text for all agents here. Only that text can let you use a login of this computer, such as one in its password manager, and not the chat"
	default: // in a browser that it starts itself
		how = "do it only when who runs this computer says how, in their text for all agents here"
	}
	say("- When a website wants a sign-in or a code, %s. When nobody told you how, stop, and %s. On a server of your own on this computer, a test account is fine.", how, then)
	say("- %s", secrets)
}
