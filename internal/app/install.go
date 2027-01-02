package app

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/ask"
	"github.com/oknormal/cloudready-outpost/internal/control"
	"github.com/oknormal/cloudready-outpost/internal/link"
	"github.com/oknormal/cloudready-outpost/internal/moves"
	"github.com/oknormal/cloudready-outpost/internal/private"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/sandbox"
	"github.com/oknormal/cloudready-outpost/internal/settings"
	"github.com/oknormal/cloudready-outpost/internal/update"
	"github.com/oknormal/cloudready-outpost/internal/window"
)

// ---- install

func (a App) install(ctx context.Context, arguments []string) error {
	var changes []settings.Wanted
	var key, server string
	wanted := a.Folder
	given, err := a.flags("install", arguments, func(set *flag.FlagSet) {
		set.Func("folder", "The folder of the product, such as ~/products/shop. Without it, the one you are in", func(path string) error {
			if path == "" {
				return errors.New("the path is missing")
			}
			wanted = settings.Typed(a.Folder, path)
			return nil
		})
		set.StringVar(&key, "key", "", "The key from CloudReady. It works once and for a short time")
		set.StringVar(&server, "server", settings.Server, "The address of CloudReady, for one of your own")
		set.Func(settings.TheUpdates, "Whether Outpost updates itself while no agent works: on, off. Without it, you are asked", want(&changes, settings.TheUpdates))
		a.choices(set, &changes, false)
	})
	if err != nil {
		return err
	}
	limited := false
	given.Visit(func(f *flag.Flag) { limited = limited || f.Name == "agent-limit" })
	if key == "" {
		return errors.New("--key is missing. Copy the command from CloudReady")
	}
	if err := settings.CheckServer(server); err != nil {
		return err
	}
	place, err := a.where().At(ctx, settings.Settings{}, "", "", wanted, true)
	if err != nil {
		return err
	}
	folder := place.Path
	// Broken settings stop it here, before the key is used up.
	before, err := a.Store.Load()
	if err != nil && !errors.Is(err, settings.ErrNone) {
		return err
	}
	if credential, err := a.Store.Credential(); err != nil {
		return err
	} else if credential != "" {
		return errors.New("this computer is connected already. Run \"outpost folders\" to change a folder, or \"outpost permissions\" to change what agents may do")
	}
	if product, err := a.Store.ProductConnection(); err != nil {
		return err
	} else if product != nil {
		return errors.New("this Outpost is connected to a product")
	}
	client := link.NewClient(server, "", a.Version)
	fresh := settings.Defaults() // what isn't in the command gets its default
	// An agent can have run this, with something else than what the person chose
	if err := fresh.Make(changes, sandboxOf); err != nil {
		return err
	}
	fresh.Logins, fresh.Prompt = before.Logins, before.Prompt // they are of the computer, not of an account
	if len(before.People) > 0 {                               // nobody gets more by this
		fresh.People = before.People
	}
	found, err := client.Look(ctx, key)
	if err != nil {
		return err
	}
	where := ""
	if server != settings.Server {
		where = " at " + server
	}
	q := ask.Question{Title: "Connect this computer?", Yes: "Connect", No: "Cancel"}
	text := fmt.Sprintf("The CloudReady account %s%s can then start agents here, with the permissions you chose. They can open everything in %s.",
		found.Account, where, settings.Show(folder))
	if p := found.Product; p != nil {
		q.Title, q.No = fmt.Sprintf("Connect this computer to %s?", p.Name), "Don’t connect"
		text = fmt.Sprintf("The CloudReady account %s%s can then start agents of the product %s here, with the permissions you chose. They can open everything in %s. No other product can be in it.",
			found.Account, where, p.Name, settings.Show(folder))
	}
	switch {
	case noSandbox():
		text += " There is no sandbox on this system, so they can open whatever you can."
	case fresh.Sandbox == protocol.SandboxOff:
		text += " These agents have no sandbox, so they can open whatever you can."
	}
	if fresh.NeedsLogins() && len(fresh.Logins) > 0 {
		text += fmt.Sprintf(" Logins that you opened for deploying stay open: %s.", shown(fresh.Logins))
	}
	if fresh.Prompt != "" {
		text += " Your starting prompt stays too, and everyone who can use this Outpost can read it in CloudReady."
	}
	switch fresh.Updates {
	case settings.On:
		text += " Outpost updates itself while no agent works."
	case settings.Off:
		text += " Outpost doesn’t update itself."
	}
	shares := found.Product != nil && found.Product.Others != protocol.Nobody
	if shares {
		text += "\n\n" + control.WhoElse(found.Product.Others, found.Product.People, fresh.Sandbox, noSandbox())
		if !noSandbox() {
			q.Other = "Only for me"
		}
	}
	q.Text = text
	answer, err := a.choose(ctx, q)
	if err != nil {
		return err
	}
	if answer == ask.No {
		return errors.New("cancelled. This computer isn't connected")
	}
	if fresh.Updates == "" && a.Updates != nil && update.Why(a.Version, a.installed()) == "" {
		if may, err := a.choose(ctx, update.MayIt); err == nil && may != ask.None { // or it is asked again when it runs
			fresh.Updates = settings.Off
			if may == ask.Yes {
				fresh.Updates = settings.On
			}
		}
	}
	if p := found.Product; p == nil {
		fresh.CommonFolder = folder // the first product gets it, or all of them with a CloudReady from before folders for products
	} else {
		one := fresh.Give(p.ID, p.Name, folder)
		if q.Other != "" && answer == ask.Yes {
			one.Others = protocol.Yes
		}
		one.Refused = shares && one.Others != protocol.Yes
	}

	if err := private.Folder(a.Store.Folder); err != nil {
		return err
	}
	credential := protocol.NewCredential()
	if err := client.Connect(ctx, protocol.Connect{Key: key, Credential: credential, Name: computer(), System: system()}); err != nil {
		return err
	}
	now, err := a.Store.SaveAccount(credential, func(s *settings.Settings) error {
		if product, err := a.Store.ProductConnection(); err != nil {
			return err
		} else if product != nil {
			return errors.New("this Outpost is connected to a product")
		}
		fresh.Server, fresh.Account, fresh.Websites, fresh.Logins, fresh.Prompt = server, found.Account, s.Websites, s.Logins, s.Prompt
		fresh.MemoryLimit = s.MemoryLimit
		if !limited {
			fresh.AgentLimit = s.AgentLimit
		}
		*s = fresh
		return nil
	})
	if err != nil { // nothing that CloudReady takes for connected stays behind
		link.NewClient(server, credential, a.Version).LogOut(ctx)
		return err
	}
	a.journal().Write("Connected to the account %s, with the folder %s", found.Account, settings.Show(folder))
	fmt.Fprintf(a.Out, "This computer is connected to CloudReady as %s.\nAgents work in %s. %s\n\n", found.Account, settings.Show(folder), place.Says)
	if len(now.Products) > 0 {
		fmt.Fprintf(a.Out, "%s\n\n", a.folderLine(now))
	}
	a.show(now)
	a.advise(now)
	if err := a.start(ctx, nil); err != nil {
		return err
	}
	a.lacking(ctx, now)
	return a.offer(ctx, now)
}

// programs are those that run outside of the sandbox, so none of them may be in the folder of the agents.
func (a App) programs() []string {
	found := []string{a.Program}
	if claude, err := exec.LookPath("claude"); err == nil {
		found = append(found, claude)
	}
	return found
}

func shown(paths []string) string {
	all := make([]string, len(paths))
	for i, path := range paths {
		all[i] = settings.Show(path)
	}
	return strings.Join(all, ", ")
}

// lacking says what has to be done before agents can start, because they never do without the sandbox that the settings ask for, and before they can
// show a page. It only says it, and installs nothing.
func (a App) lacking(ctx context.Context, s settings.Settings) {
	var problems, pages, window []sandbox.Problem
	if a.Problems != nil && s.Sandbox != protocol.SandboxOff {
		ctx, done := context.WithTimeout(ctx, time.Minute) // one try of the sandbox alone can take 40 s
		defer done()
		problems = a.Problems(ctx)
		if a.PageProblems != nil && (s.BrowserLocalhost == settings.OwnPorts || s.BrowserLocalhost == settings.AllPorts) {
			pages = a.PageProblems()
		}
	}
	if a.WindowProblems != nil {
		window = a.WindowProblems()
	}
	if len(problems)+len(pages)+len(window) == 0 {
		return
	}
	if noSandbox() {
		// There is no window for pages on such a computer either
		for _, p := range problems {
			fmt.Fprintf(a.Out, "\n%s. Agents start here without a sandbox.\n", p.What)
		}
		return
	}
	say := func(title string, list []sandbox.Problem) {
		if len(list) == 0 {
			return
		}
		fmt.Fprintln(a.Out, "\n"+title)
		for _, p := range list {
			fmt.Fprintf(a.Out, "\n- %s\n", p.What)
			if p.Fix != "" {
				fmt.Fprintf(a.Out, "  To fix it, run:\n\n%s\n", p.Fix)
			}
		}
	}
	say("No agent can start yet, because the sandbox doesn't work on this computer:", problems)
	say("Agents can't show you pages in a window yet:", pages)
	say("The window of Outpost can't open yet. Agents run all the same:", window)
	fmt.Fprintln(a.Out, "\nOutpost doesn't change the system by itself. To check again: outpost status")
}

// advise says what the settings don't prevent.
func (a App) advise(s settings.Settings) {
	fmt.Fprintln(a.Out)
	if s.Sandbox == protocol.SandboxOff || noSandbox() {
		fmt.Fprintln(a.Out, "Without the sandbox, an agent can open whatever you can, push to main with a script, and change these settings.")
		if !noSandbox() {
			fmt.Fprintln(a.Out, "Your agents are told that they can work and push in every project on this computer. What you allow counts there too.")
		}
	} else {
		fmt.Fprintln(a.Out, "The sandbox keeps commands in the folder. It catches mistakes and most tricks, but it isn't a guarantee.")
	}
	if s.Graphics == protocol.Allow && s.Sandbox == protocol.SandboxOn && !noSandbox() {
		fmt.Fprintln(a.Out, "What uses the graphics card can reach its driver, a large part of the system that the sandbox doesn't protect.")
	}
	switch s.Permissions.Internet {
	case protocol.Allow:
		fmt.Fprintln(a.Out, "The internet is open, so an agent could send away what is in the folder, including keys.")
	case protocol.Listed:
		if s.Sandbox == protocol.SandboxOff || noSandbox() {
			fmt.Fprintln(a.Out, "\"Only these websites\" is part of the sandbox. Without it, agents reach all of the internet.")
		} else {
			fmt.Fprintln(a.Out, "Agents only reach the websites on your list: outpost websites. Some of them take data, such as GitHub, so a script could still send\nsomething away there.")
		}
	}
	if !noSandbox() && s.NeedsLogins() && len(s.Logins) > 0 {
		if s.Permissions.Deploy == protocol.Allow {
			fmt.Fprintln(a.Out, "Every command of an agent can read the logins that you opened: outpost logins")
		} else {
			fmt.Fprintln(a.Out, "A deploy command that you allow can read the logins that you opened: outpost logins")
		}
	}
	fmt.Fprintln(a.Out, "Pushing to main and deploying are recognised by their commands, and a script can hide those. So protect the main branch on GitHub, and keep\ndeploy keys out of the folder.")
}

// ---- uninstall

func (a App) uninstall(ctx context.Context, arguments []string) error {
	if _, err := a.flags("uninstall", arguments, nil); err != nil {
		return err
	}
	if err := a.halfMoved(); err != nil { // before anything ends that would have to be connected again
		return err
	}
	products, unreadable := a.connected()
	untold, still, _ := a.disconnect(ctx, products)
	names := a.called(append(untold, still...)) // the keys of all are deleted here
	if _, err := a.end(ctx); err != nil {
		return err
	}
	if err := a.halfMoved(); err != nil {
		return err
	}
	if err := a.Service.Remove(); err != nil {
		return err
	}
	if a.Apps != nil {
		if err := a.Apps.Remove(); err != nil {
			return err
		}
	}
	// Broken settings or no connection must not keep anyone from uninstalling. Then the person ends the login in CloudReady.
	ended := true
	if credential, err := a.Store.Credential(); err != nil || credential != "" {
		_, client, err := a.client()
		if err == nil {
			err = client.LogOut(ctx)
		}
		ended = err == nil
	}
	// After a crash, there is still what the agents had
	if err := errors.Join(sandbox.Remove(a.Store.Agents()), a.Store.Remove()); err != nil {
		return err
	}
	update.Clean(a.installed(), "") // the versions beside the program, also one that is ready
	fmt.Fprintln(a.Out, "The settings, the login and the log of Outpost are deleted from this computer.")
	if !ended {
		fmt.Fprintln(a.Out, "CloudReady couldn't be told. Press \"Disconnect\" at this computer in your account settings too.")
	}
	if unreadable != nil {
		names = "each product that it was connected to"
	}
	if names != "" {
		fmt.Fprintf(a.Out, "CloudReady couldn't be told that this computer is disconnected. %s\n", byHand(names))
	}
	fmt.Fprintf(a.Out, "The last thing that is left is the program itself: %s\n", a.Program)
	beside := filepath.Join(filepath.Dir(a.installed()), window.Program)
	if _, err := os.Stat(beside); err == nil {
		fmt.Fprintf(a.Out, "Its window is beside it: %s\n", beside)
	}
	return nil
}

// halfMoved says when projects were only partly moved. Only the file about that, which goes with Outpost, knows how to bring them together.
func (a App) halfMoved() error {
	if half, err := (moves.Journal{File: a.Store.Moves()}).Unfinished(); err == nil && half != nil {
		return errors.New("some projects were only partly moved. Run \"outpost start\" and then \"outpost folders\" to finish that first")
	}
	return nil
}
