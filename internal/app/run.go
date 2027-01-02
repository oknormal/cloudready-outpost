package app

import (
	"cmp"
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/background"
	"github.com/oknormal/cloudready-outpost/internal/control"
	"github.com/oknormal/cloudready-outpost/internal/link"
	"github.com/oknormal/cloudready-outpost/internal/local"
	"github.com/oknormal/cloudready-outpost/internal/private"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
	"github.com/oknormal/cloudready-outpost/internal/update"
)

// ---- start, run and stop

func (a App) start(ctx context.Context, arguments []string) error {
	if _, err := a.flags("start", arguments, nil); err != nil {
		return err
	}
	if _, err := a.Store.Load(); err != nil {
		return err
	}
	if a.Apps != nil {
		if err := a.Apps.Add(a.Program); err != nil { // it runs all the same
			fmt.Fprintf(a.Out, "\nOutpost couldn't be put among your apps: %v\n", err)
		}
	}
	if _, err := local.Ask(a.Store.Socket(), local.Reload, "", false); errors.Is(err, local.ErrNotRunning) {
		err := a.Service.Install(a.Program)
		if errors.Is(err, background.ErrOnlyNow) {
			fmt.Fprintf(a.Out, "\nOutpost was started, but %v.\nAfter a restart, run: outpost start\n", err)
		} else if err != nil {
			return fmt.Errorf("Outpost couldn't be started: %w", err)
		}
	}
	// Whether it works is said here, and not only in a log.
	for end := time.Now().Add(10 * time.Second); ; {
		said, err := local.Ask(a.Store.Socket(), local.Look, "", false)
		if err == nil && said.State.Link.State != link.Connecting {
			fmt.Fprintf(a.Out, "\nOutpost runs. %s.\n", connection(said.State))
			if settings.KindOf(said.State.Have, "") == nil {
				fmt.Fprintln(a.Out, "No agent is enabled. Choose one in Outpost’s Agents page, or run: outpost agents on NAME")
			}
			return nil
		}
		if time.Now().After(end) {
			if err != nil {
				return fmt.Errorf("Outpost didn't start. The log may say why: %s", a.Store.Log())
			}
			fmt.Fprintln(a.Out, "\nOutpost runs, and is still connecting. See: outpost status")
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second / 5):
		}
	}
}

// open is what the entry among the apps does. All that it says to the one that runs is to open its window.
func (a App) open(ctx context.Context, arguments []string) error {
	if _, err := a.flags("open", arguments, nil); err != nil {
		return err
	}
	err := a.front(ctx)
	if err != nil && a.Tell != nil { // whoever pressed the entry sees no terminal
		a.Tell("Outpost can’t open", err.Error())
	}
	return err
}

func (a App) front(ctx context.Context) error {
	token := cmp.Or(os.Getenv("XDG_ACTIVATION_TOKEN"), os.Getenv("DESKTOP_STARTUP_ID"))
	return a.reach(ctx, func() error { return local.ToFront(a.Store.Socket(), token) })
}

// running says whether there is one, also while it is still starting or stopping its agents.
func (a App) running() bool {
	unlock, err := private.TryLock(a.Store.Running())
	if err == nil {
		unlock()
	}
	return errors.Is(err, private.ErrLocked)
}

func (a App) run(ctx context.Context, arguments []string) error {
	if _, err := a.flags("run", arguments, nil); err != nil {
		return err
	}
	// Nobody sees the output of one that runs in the background, and "start" and "open" name the log
	failed := func(err error) error {
		a.journal().Write("Outpost couldn't start: %v", err)
		return err
	}
	if _, err := a.Store.Load(); errors.Is(err, settings.ErrNone) { // before the folder is made
		return err
	} else if err != nil {
		return failed(err)
	}
	if err := private.Folder(a.Store.Folder); err != nil {
		return err
	}
	if a.tries() && a.free() {
		return code(a.keeper().Keep(ctx))
	}
	unlock, err := private.TryLock(a.Store.Running())
	if errors.Is(err, private.ErrLocked) {
		return errors.New("Outpost runs already")
	}
	if err != nil {
		return failed(err)
	}
	unlock = sync.OnceFunc(unlock)
	defer unlock()
	go func() {
		if err := a.Service.Renew(a.Program); err != nil {
			a.journal().Write("What starts Outpost couldn't be brought up to date: %v", err)
		}
	}()
	var c *control.Control
	var updater *update.Updater
	press, check := func(agreed bool, version string) { updater.Press(agreed, version) }, func() { updater.Check() }
	if a.Updates == nil {
		press, check = nil, nil
	} else if !a.Updates.Kept {
		update.Clean(a.installed(), a.Store.Update())
	}
	show := func(protocol.Shown) { // the agent limit is all that there is
		if a.ChooseLimit != nil {
			go c.ChooseLimit(a.ChooseLimit)
		}
	}
	c, err = control.New(control.Config{
		Version: a.Version, Computer: computer(), System: system(), NoSandbox: noSandbox(), Store: a.Store, Journal: a.journal(), Runner: a.Runner, Look: a.Look, Find: a.Find,
		Desktop: a.Desktop, Times: a.Times, Programs: a.programs(), Repositories: a.Repositories, Terminals: a.Terminals, Machine: a.Machine, Open: a.Open,
		Together: a.Together, Pick: a.Pick, Show: show, Graphics: a.Graphics, Browser: a.Browser, Update: press, Check: check, Memory: a.Memory,
	})
	if err != nil {
		return failed(err)
	}
	before := ctx
	ctx, quit := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer quit()
	newer := false // it ends to go on as a new version
	if a.Updates != nil {
		updater = a.updater(c, func() { newer = true; quit() })
	}
	if err := local.Serve(ctx, a.Store.Socket(), local.Running{Control: c, NoIcon: a.Icon.Missing, Front: a.Icon.Front, Quit: quit}); err != nil {
		return failed(fmt.Errorf("other commands couldn't reach Outpost: %w", err))
	}
	over := make(chan struct{})
	var updating sync.WaitGroup
	if updater != nil {
		updating.Go(func() { updater.Run(ctx) })
	}
	go func() {
		defer close(over)
		c.Run(ctx)
		updating.Wait()
	}()
	a.Icon.Show(over, c, quit)
	<-over
	if newer {
		unlock()
		return a.again(before)
	}
	return nil
}

func (a App) stop(ctx context.Context, arguments []string) error {
	var agents bool
	var one string
	if _, err := a.flags("stop", arguments, func(set *flag.FlagSet) {
		set.BoolVar(&agents, "agents", false, "Only stop the agents. Outpost goes on")
		set.StringVar(&one, "agent", "", "Only stop this agent, by its name or number in \"outpost status\"")
	}); err != nil {
		return err
	}
	if agents && one != "" {
		return errors.New("--agents stops all of them, and --agent only one. Take one of the two")
	}
	if agents || one != "" {
		return a.stopSome(agents, one)
	}
	was, err := a.end(ctx)
	if err != nil {
		return err
	}
	if was {
		fmt.Fprintln(a.Out, "Outpost and its agents stopped. Start it again with: outpost start")
	} else {
		fmt.Fprintln(a.Out, "Outpost isn't running.")
	}
	return nil
}

// end stops the one that runs, and waits until it is gone. It says whether there was one.
func (a App) end(ctx context.Context) (bool, error) {
	if _, err := os.Stat(a.Store.Folder); err != nil {
		return false, nil
	}
	_, err := local.Ask(a.Store.Socket(), local.Quit, "", false)
	if err != nil && !errors.Is(err, local.ErrNotRunning) {
		return false, err
	}
	was := err == nil // it can be gone before the first look at the lock
	if was {
		fmt.Fprintln(a.Out, "Stopping…")
	}
	for end := time.Now().Add(30 * time.Second); ; {
		unlock, err := private.TryLock(a.Store.Running())
		if err == nil {
			unlock()
			return was, nil
		}
		if !errors.Is(err, private.ErrLocked) {
			return was, err
		}
		was = true
		if time.Now().After(end) {
			return was, errors.New("Outpost is still stopping its agents. Try again in a moment")
		}
		select {
		case <-ctx.Done():
			return was, ctx.Err()
		case <-time.After(time.Second / 10):
		}
	}
}
