package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/ask"
	"github.com/oknormal/cloudready-outpost/internal/local"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

// leaving is how long CloudReady has to confirm that products are disconnected.
var leaving = 15 * time.Second

// connected gives the products that this computer is connected to with a key of their own. The login of an account has nothing to do with them.
func (a App) connected() ([]settings.ProductBinding, error) {
	all, err := a.Store.ProductBindings()
	return slices.DeleteFunc(all, func(p settings.ProductBinding) bool { return p.Credential == "" }), err
}

// called gives the names of products, as people see them: "Shop, Blog and Notes".
func (a App) called(products []settings.ProductBinding) string {
	now, _ := a.Store.Load() // with broken settings, the names from when they were connected are enough
	names := make([]string, len(products))
	for i, p := range products {
		names[i] = p.Product.Name
		if one := now.Product(p.Product.ID); one != nil {
			names[i] = one.Name
		}
	}
	if last := len(names) - 1; last > 0 {
		return strings.Join(names[:last], ", ") + " and " + names[last]
	}
	return strings.Join(names, "")
}

// disconnect ends the connections to these products, and gives those for which CloudReady didn't confirm it. Only the Outpost that runs can tell CloudReady,
// so without one that is all of them.
func (a App) disconnect(ctx context.Context, products []settings.ProductBinding) []settings.ProductBinding {
	if len(products) == 0 {
		return nil
	}
	for _, p := range products {
		// One that is being disconnected already fails here, and counts all the same
		if _, err := local.Ask(a.Store.Socket(), local.Leave, p.Product.ID, false); errors.Is(err, local.ErrNotRunning) {
			return products
		}
	}
	fmt.Fprintln(a.Out, "Disconnecting…")
	for end := time.Now().Add(leaving); ; time.Sleep(time.Second / 20) {
		now, err := a.connected()
		left := slices.DeleteFunc(slices.Clone(products), func(p settings.ProductBinding) bool {
			return err == nil && !slices.ContainsFunc(now, func(one settings.ProductBinding) bool { return one.ProductConnection == p.ProductConnection })
		})
		if len(left) == 0 || time.Now().After(end) || ctx.Err() != nil {
			return left
		}
	}
}

// byHand says how the person disconnects products that CloudReady wasn't told about.
func byHand(names string) string {
	return fmt.Sprintf("Press \"Disconnect\" at this computer in CloudReady, under Outposts in the settings of %s.", names)
}

// logoutProducts disconnects the products with a key of their own, after a question. They stay connected without a yes, and that is an error: whoever logs
// out wants to cut this computer off.
func (a App) logoutProducts(ctx context.Context, products []settings.ProductBinding) error {
	names, its := a.called(products), "Its"
	if len(products) > 1 {
		its = "Their"
	}
	if !a.running() {
		return fmt.Errorf("this computer is still connected to %s, and Outpost has to run to end that. Run \"outpost start\", and then \"outpost logout\" again", names)
	}
	yes, err := a.decide(ctx, ask.Question{Title: fmt.Sprintf("Disconnect this computer from %s?", names), Yes: "Disconnect", No: "Cancel",
		Text: its + " agents here stop. The folders and the permissions stay. To connect again, you need a new code from CloudReady."})
	if err != nil {
		return fmt.Errorf("this computer is still connected to %s: %w", names, err)
	}
	if !yes {
		return fmt.Errorf("cancelled. This computer is still connected to %s", names)
	}
	left := a.disconnect(ctx, products)
	a.journal().Write("Disconnected from %s, with logout", names)
	fmt.Fprintf(a.Out, "This computer is disconnected from %s. The folders and the permissions stay.\n", names)
	if len(left) > 0 {
		fmt.Fprintf(a.Out, "CloudReady couldn't be told yet. Outpost tries again while it runs, or do it yourself: %s\n", byHand(a.called(left)))
	}
	return nil
}
