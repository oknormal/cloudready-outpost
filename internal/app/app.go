// Package app has the commands of Outpost.
package app

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/apps"
	"github.com/oknormal/cloudready-outpost/internal/ask"
	"github.com/oknormal/cloudready-outpost/internal/background"
	"github.com/oknormal/cloudready-outpost/internal/control"
	"github.com/oknormal/cloudready-outpost/internal/journal"
	"github.com/oknormal/cloudready-outpost/internal/link"
	"github.com/oknormal/cloudready-outpost/internal/local"
	"github.com/oknormal/cloudready-outpost/internal/memory"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/sandbox"
	"github.com/oknormal/cloudready-outpost/internal/settings"
	"github.com/oknormal/cloudready-outpost/internal/view"
)

// App is Outpost with everything around it, so that tests can put something else there.
type App struct {
	Version string
	Out     io.Writer
	Store   settings.Store
	// Folder is where the command was typed.
	Folder  string
	Program string // the full path of this program
	// Updates is how it updates itself. Without it, it doesn't.
	Updates *Updates
	// Administrator says that the command was given with the rights of one. Then it does nothing.
	Administrator bool
	Desktop       ask.Person
	Terminal      ask.Terminal
	Runner        agents.Runner
	// Look says whether an agent of this computer can start, for control.Config.
	Look func(ctx context.Context, kind settings.Kind) (version string, err error)
	// Find looks which agents are installed that aren't in this list, for control.Config.
	Find    func(has []settings.Kind) []settings.Kind
	Service background.Service
	// Apps is where people find Outpost to open its window. Without it, it isn't put there.
	Apps  apps.Place
	Icon  Icon
	Times link.Times
	// Together says which folders belong to one repository, for the folder of a product.
	Together func(ctx context.Context, folder, path string) ([]string, error)
	// Pick is the folder question of the system.
	Pick control.Picker
	// Open shows an address in the browser.
	Open func(address string) error
	// Newest gives the version of the latest release. Without it, "status" doesn't look for a newer one.
	Newest func(context.Context) (string, error)
	// Problems says what the sandbox needs on this computer and doesn't have. Without it, nothing is checked here.
	Problems func(context.Context) []sandbox.Problem
	// PageProblems is the same for the window in which agents show pages.
	PageProblems func() []sandbox.Problem
	// WindowProblems is the same for the window of Outpost itself.
	WindowProblems func() []sandbox.Problem
	// Tell shows something to a person who has no terminal.
	Tell func(title, text string) error
	// Repositories gives the repositories in a folder, as full paths, or why the folder can't be used. Without it, none are looked for.
	Repositories func(ctx context.Context, folder string) ([]string, error)
	// Terminals gives what finds agents in terminals that are connected to a CloudReady. Without it, none are found, and none can be ended.
	Terminals func(server string) control.Terminals
	// Machine is this computer, for what it has and how busy it is. Without it, CloudReady hears nothing about that.
	Machine control.Machine
	// Memory holds agents to their memory limits. Without it there are none.
	Memory *memory.Guard
	// Graphics says whether there is a graphics card, and whether the sandbox closes it. Without it, the setting for that isn't offered.
	Graphics func() (there, closes bool)
	// Browser says what the browser lacks that agents would have with settings.Headless or settings.Debugger, or nothing. Without it, there is none here.
	Browser func(preferred protocol.Permission) string
	// ChooseLimit is the question of the system for the agent limit. Without it, CloudReady can't open that here.
	ChooseLimit control.LimitPicker
}

// Icon is the one in the taskbar.
type Icon interface {
	// Show has it there until over is closed, and only returns then. It goes on without one where it can't be shown.
	Show(over <-chan struct{}, c *control.Control, quit func())
	// Missing says why there is none, or nothing when it is there.
	Missing() string
	// Front opens the window, or brings it to the front. token is what the desktop gave for that to the one that the person pressed. When the window can't
	// open, it says to them why.
	Front(token string) error
}

type command struct {
	name, about string
	do          func(App, context.Context, []string) error
}

func commands() []command {
	return []command{
		{"open", "Open the window of Outpost, and start Outpost when it isn't running", App.open},
		{"install", "Connect this computer to CloudReady. Copy the command with its key from there", App.install},
		{"products", "Show the products that this computer is connected to, or change one, such as: products --connect CODE", App.products},
		{"connect", "Answer whether this computer is connected to a product, who can use it, and where its folder is", App.connect},
		{"folders", "Show the folder of each product, give them others, and move their projects there or back", App.folders},
		{"folder", "Change the folder of a product, such as: folder --product Shop ~/products/shop", App.folder},
		{"agents", "Show which agents this computer has, or add any other one by its command, such as: agents add quill --login ~/.quill -- quill --acp", App.agents},
		{"permissions", "Show what agents may do, or change it, such as: permissions --deploy ask. With --user, for the agents of one other person", App.permissions},
		{"limit", "Show how many agents run at a time, or change it, such as: limit 10", App.limit},
		{"memory", "Show how much memory all agents can use together, or change it, such as: memory 24, memory automatic or memory off", App.memory},
		{"prompt", "Show what Outpost tells every agent here first. Your part of it is changed in CloudReady", App.prompt},
		{"websites", "Show the websites for \"Only these websites\", or change them, such as: websites --add example.com", App.websites},
		{"logins", "Show the logins that agents may read for deploying, or change them, such as: logins --add ~/.aws", App.logins},
		{"approve", "Answer what waits for you: new chats, what agents of others want to push or deploy, agents that need more memory, agents that didn't come back, and settings that an agent proposes", App.approve},
		{"migrate", "Show your agents in terminals, or move one to Outpost, such as: migrate 1", App.migrate},
		{"status", "Show the connection, the agents and the settings", App.status},
		{"update", "Install a newer version now, or change whether Outpost does that by itself, such as: update --by-itself on", App.update},
		{"start", "Start Outpost in the background", App.start},
		{"stop", "Stop Outpost and its agents, or with --agents only the agents. It stays connected to your account", App.stop},
		{"login", "Log this computer in again, in your browser", App.login},
		{"logout", "Stop the agents and log this computer out, also of products that were connected with a code. The folders and the permissions stay", App.logout},
		{"uninstall", "Disconnect this computer, and delete the settings and the log", App.uninstall},
		{"run", "Run Outpost in this terminal", App.run},
		{"version", "Show the version", func(a App, _ context.Context, _ []string) error { fmt.Fprintln(a.Out, a.Version); return nil }},
	}
}

// Do runs one command.
func (a App) Do(ctx context.Context, arguments []string) error {
	name, rest := "help", []string(nil)
	if len(arguments) > 0 {
		name, rest = arguments[0], arguments[1:]
	}
	if name == "help" || name == "-h" || name == "--help" {
		fmt.Fprint(a.Out, "Outpost starts agents on this computer for your chats in CloudReady.\n\n")
		for _, c := range commands() {
			fmt.Fprintf(a.Out, "  %-12s %s\n", c.name, c.about)
		}
		return nil
	}
	for _, c := range commands() {
		if c.name != name {
			continue
		}
		if name != "version" && a.Administrator {
			return errors.New("Outpost only runs as yourself, and not as an administrator or root")
		}
		if err := c.do(a, ctx, rest); !errors.Is(err, flag.ErrHelp) {
			return err
		}
		return nil
	}
	return fmt.Errorf("there is no command %q. Run \"outpost help\"", name)
}

// flags reads those of a command, and refuses everything else.
func (a App) flags(name string, arguments []string, define func(*flag.FlagSet)) (*flag.FlagSet, error) {
	set := flag.NewFlagSet(name, flag.ContinueOnError)
	set.SetOutput(a.Out)
	if define != nil {
		define(set)
	}
	if err := set.Parse(arguments); err != nil {
		return nil, err
	}
	if set.NArg() > 0 {
		return nil, fmt.Errorf("%q isn't a setting of %q", set.Arg(0), name)
	}
	return set, nil
}

// want is a flag that changes a setting. It refuses a value that the setting can't have before anything else is done.
func want(into *[]settings.Wanted, setting string) func(string) error {
	return func(value string) error {
		one := settings.Wanted{Setting: setting, Value: value}
		*into = append(*into, one)
		// The browser of the person fits without a sandbox, and all flags together say whether there is one
		return new(settings.Defaults()).Make([]settings.Wanted{one}, func(settings.Settings) protocol.Sandbox { return protocol.SandboxOff })
	}
}

// decide is choose for a question with two buttons.
func (a App) decide(ctx context.Context, q ask.Question) (bool, error) {
	answer, err := a.choose(ctx, q)
	return answer == ask.Yes, err
}

// choose asks on the desktop, or in the terminal when there is no desktop. Without an answer it never goes on.
func (a App) choose(ctx context.Context, q ask.Question) (ask.Answer, error) {
	ctx, done := context.WithTimeout(ctx, 10*time.Minute)
	defer done()
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM) // so that no question stays that nobody waits for
	defer stop()
	fmt.Fprintf(a.Out, "Waiting for your answer, on your desktop or in this terminal: %s\n", q.Title)
	answer, err := ask.Either{a.Desktop, a.Terminal}.Ask(ctx, q)
	switch {
	case errors.Is(err, ask.ErrNobody):
		return ask.None, errors.New("Outpost could not open a desktop prompt or reach the terminal for this command. An agent can run inside your terminal without passing it to subprocesses. Run the command directly at your shell prompt to confirm")
	case err != nil:
		return ask.None, err
	case answer == ask.None:
		return ask.None, errors.New("nobody answered, so nothing was done")
	}
	return answer, nil
}

func (a App) journal() *journal.Journal { return journal.Open(a.Store.Log()) }

// noSandbox is for computers where Outpost has none: a Windows that is too old for it, and Windows Server. It only asks once, and not as
// this package starts, because the programs of the sandbox start it too.
var noSandbox = sync.OnceValue(func() bool { return !sandbox.Supported() })

// sandboxOf is the sandbox that counts with these settings.
func sandboxOf(s settings.Settings) protocol.Sandbox {
	if noSandbox() {
		return protocol.SandboxNone
	}
	return s.Sandbox
}

func system() protocol.System {
	if runtime.GOOS == "darwin" {
		return protocol.MacOS
	}
	return protocol.System(runtime.GOOS)
}

func computer() string {
	name, _ := os.Hostname()
	if name = protocol.Line(strings.TrimSuffix(name, ".local"), 200); name == "" {
		return "computer"
	}
	return name
}

// client speaks as this computer.
func (a App) client() (settings.Settings, *link.Client, error) {
	now, err := a.Store.Load()
	if err != nil {
		return now, nil, err
	}
	credential, err := a.Store.Credential()
	if err == nil && credential == "" {
		err = errors.New("this computer isn't logged in. Run: outpost login")
	}
	return now, link.NewClient(now.Server, credential, a.Version), err
}

// poke tells Outpost, when it runs, that something is different. When it doesn't, the next start reads it anyway.
func (a App) poke() error {
	_, err := a.poked()
	return err
}

// poked is poke, and gives how all is then, or nil when Outpost doesn't run.
func (a App) poked() (*control.State, error) {
	said, err := local.Ask(a.Store.Socket(), local.Reload, "", false)
	if errors.Is(err, local.ErrNotRunning) {
		fmt.Fprintln(a.Out, "Outpost isn't running. Start it with: outpost start")
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &said.State, nil
}

// changed is poke after something was changed that agents keep, and says which of them still have what was before.
func (a App) changed() error {
	now, err := a.poked()
	if now == nil {
		return err
	}
	if !a.sayEarlier(*now) {
		fmt.Fprintln(a.Out, "\nThis counts for all agents.")
	}
	return nil
}

// sayEarlier says how to restart the agents that have earlier settings, when there are some.
func (a App) sayEarlier(s control.State) bool {
	r := view.Of(s).Settings.Restart
	if r == nil {
		return false
	}
	fmt.Fprintf(a.Out, "\n%s. %s\nRun: outpost permissions --restart\n", r.Title, r.Text)
	return true
}
