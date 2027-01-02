package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"slices"
	"syscall"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/control"
	"github.com/oknormal/cloudready-outpost/internal/link"
	"github.com/oknormal/cloudready-outpost/internal/local"
	"github.com/oknormal/cloudready-outpost/internal/login"
)

func (a App) here() login.Login {
	return login.Login{Store: a.Store, Version: a.Version, Computer: computer(), System: system(), Every: a.Times.Login}
}

func (a App) login(ctx context.Context, arguments []string) error {
	if _, err := a.flags("login", arguments, nil); err != nil {
		return err
	}
	before, err := a.Store.Load()
	if err != nil {
		return err
	}
	if before.Account == "" {
		return errors.New("connect a product in Outpost Settings → Products with the code from CloudReady; account login is only for an existing shared connection")
	}
	waiting, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	now, err := a.here().In(waiting, func(code, address string) {
		if err := a.Open(address); err == nil {
			fmt.Fprint(a.Out, "CloudReady opens in your browser. If it doesn't, go to:\n")
		} else {
			fmt.Fprint(a.Out, "No browser could be opened here. Open this address in one, on any computer:\n")
		}
		fmt.Fprintf(a.Out, "  %s\n\nThe page has to show this code too: %s\nWaiting until you log in there…\n", address, code)
	})
	switch {
	case err == nil:
	case waiting.Err() != nil:
		return errors.New("cancelled. This computer isn't logged in")
	case errors.Is(err, link.ErrOver):
		return fmt.Errorf("%w. This computer isn't logged in", err)
	default:
		return err
	}
	stop()
	a.journal().Write("Logged in as %s", now.Account)
	fmt.Fprintf(a.Out, "This computer is logged in as %s.\n", now.Account)
	fmt.Fprintln(a.Out, "It has the folder and permissions that it had.")
	if now.Prompt != "" {
		fmt.Fprintln(a.Out, "Your starting prompt is there too, and everyone who can use this Outpost can read it in CloudReady.")
	}
	return a.start(ctx, nil)
}

func (a App) logout(ctx context.Context, arguments []string) error {
	if _, err := a.flags("logout", arguments, nil); err != nil {
		return err
	}
	products, err := a.connected()
	if err != nil {
		return err
	}
	credential, err := a.Store.Credential()
	if err == nil && credential == "" && len(products) == 0 {
		fmt.Fprintln(a.Out, "This computer isn't logged in.")
		return nil
	}
	if err != nil || credential != "" {
		if err := a.logoutAccount(ctx); err != nil {
			return err
		}
	}
	if len(products) == 0 {
		return nil
	}
	return a.logoutProducts(ctx, products)
}

// logoutAccount ends the login of an account, and with it the connection that products without a key of their own share.
func (a App) logoutAccount(ctx context.Context) error {
	running := false
	err := a.here().Out(ctx, func() {
		_, err := local.Ask(a.Store.Socket(), local.Reload, "", false)
		running = !errors.Is(err, local.ErrNotRunning)
	})
	untold := errors.Is(err, login.ErrUntold)
	if err != nil && !untold {
		return err
	}
	a.journal().Write("Logged out")
	stopped := !running || a.quiet(ctx)
	fmt.Fprintln(a.Out, "This computer is logged out. Its folder and permissions stay. What CloudReady kept about it is deleted, such as its prompt and who can use it. Log in again with: outpost login")
	if untold {
		fmt.Fprintln(a.Out, "CloudReady couldn't be told. Press \"Disconnect\" at this computer in your account settings too.")
	}
	if !stopped {
		return errors.New("Outpost is still stopping its agents. See: outpost status")
	}
	return nil
}

// quiet waits until Outpost, which runs, is logged out and has no agents of that login any more.
func (a App) quiet(ctx context.Context) bool {
	for end := time.Now().Add(30 * time.Second); time.Now().Before(end) && ctx.Err() == nil; time.Sleep(time.Second / 20) {
		said, err := local.Ask(a.Store.Socket(), local.Look, "", false)
		if errors.Is(err, local.ErrNotRunning) {
			return true
		}
		if err != nil || said.State.Legacy || slices.ContainsFunc(said.State.Agents, func(one control.Agent) bool { return one.Legacy }) {
			continue
		}
		// With products that have a key of their own, Link is that of one of those
		if said.State.Link.State == link.LoggedOut || said.State.ProductAccess != nil {
			return true
		}
	}
	return false
}
