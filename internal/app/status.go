package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/oknormal/cloudready-outpost/internal/control"
	"github.com/oknormal/cloudready-outpost/internal/link"
	"github.com/oknormal/cloudready-outpost/internal/local"
	"github.com/oknormal/cloudready-outpost/internal/newest"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
	"github.com/oknormal/cloudready-outpost/internal/update"
	"github.com/oknormal/cloudready-outpost/internal/view"
)

// ---- status

func (a App) status(ctx context.Context, arguments []string) error {
	if _, err := a.flags("status", arguments, nil); err != nil {
		return err
	}
	fmt.Fprintf(a.Out, "Outpost %s\n", a.Version)
	if os.Getenv("OUTPOST_TRIAL_STATUS") == "1" {
		// A capability test never opens a socket, reads settings or checks for updates.
		home := os.Getenv("OUTPOST_HOME")
		if !filepath.IsAbs(home) || home != a.Store.Folder {
			return errors.New("missing isolated Outpost home")
		}
		if entries, err := os.ReadDir(home); err != nil || len(entries) != 0 {
			return errors.New("expected an empty Outpost home")
		}
		fmt.Fprintln(a.Out, "Not set up on this computer. Run outpost open to connect a product.")
		return nil
	}
	defer a.sayNewer(a.lookForNewer(ctx))
	said, err := local.Ask(a.Store.Socket(), local.Look, "", false)
	if err != nil && !errors.Is(err, local.ErrNotRunning) {
		return err
	}
	running := err == nil
	now, broken := a.Store.Load()
	if errors.Is(broken, settings.ErrNone) {
		fmt.Fprintln(a.Out, "Not set up on this computer. Run outpost open to connect a product, or without a screen: outpost products --connect CODE")
		return nil
	}
	credential, _ := a.Store.Credential()
	bindings, pairErr := a.Store.ProductBindings()
	hasProduct := slices.ContainsFunc(bindings, func(p settings.ProductBinding) bool { return p.Credential != "" })
	switch {
	case pairErr != nil:
		return pairErr
	case credential == "" && !hasProduct && len(bindings) == 0 && now.Account != "":
		fmt.Fprintln(a.Out, "Not logged in. Log in with: outpost login")
	case credential == "" && !hasProduct && len(bindings) == 0:
		fmt.Fprintln(a.Out, "No connection. Open Outpost settings to connect a product, or run: outpost products --connect CODE")
	case !running:
		fmt.Fprintln(a.Out, "Not running. Start it with: outpost start")
		fmt.Fprintln(a.Out, connection(stopped(now, credential != "", bindings)))
	default:
		fmt.Fprintln(a.Out, connection(said.State))
		if said.NoIcon != "" {
			fmt.Fprintf(a.Out, "No icon in the taskbar: %s\n", said.NoIcon)
		} else {
			fmt.Fprintln(a.Out, "The icon is in the taskbar")
		}
	}
	if broken != nil {
		return broken
	}
	if running {
		for _, j := range said.State.Open {
			if !j.Refused {
				q, _ := j.Question(now, noSandbox())
				fmt.Fprintf(a.Out, "\n%s Run: outpost connect\n", q.Title)
			}
		}
		count := len(said.State.Agents)
		for _, one := range said.State.Agents {
			count += len(one.Helpers)
		}
		fmt.Fprintf(a.Out, "\nAgents: %d of %d\n", count, said.State.Settings.AgentLimit)
		for i, one := range said.State.Agents {
			state := string(one.State)
			if one.State == protocol.Waiting {
				state = "waits for you. Run: outpost approve"
			} else if one.Restarting {
				state = "restarting"
			} else if one.Proposes != nil && len(one.Yours) == 0 && (one.Asks > 0 || one.Needs == protocol.Safeguard) {
				state = "asks you something in the chat, and to change settings. Run: outpost approve"
			} else if len(one.Yours) > 0 || one.Proposes != nil {
				state = "asks you something. Run: outpost approve"
			} else if one.By != "" && (one.Asks > 0 || one.Needs != "" && one.Needs != protocol.UsageLimit) {
				state = "waits for an answer"
			} else if one.Asks > 0 || one.Needs == protocol.Safeguard {
				state = "asks you something in the chat"
			} else if one.Needs == protocol.UsageLimit {
				state = "reached the usage limit of " + one.Kind
			} else if one.Needs != "" {
				state = "can't continue by itself. Look in the chat"
			} else if one.Waits != "" {
				state = strings.ToLower(string(one.Waits[:1])) + string(one.Waits[1:])
			} else if len(one.Helpers) > 0 {
				state += ", with " + strings.Join(one.Helpers, " and ")
			}
			fmt.Fprintf(a.Out, "  %d  %s, %s in %s: %s\n", i+1, calledAs(one), one.Product, one.Folder, state)
			if one.Ended != "" {
				fmt.Fprintf(a.Out, "    %s\n", one.Ended)
			}
		}
		for _, one := range view.Of(said.State).Needs {
			if one.Lost {
				fmt.Fprintf(a.Out, "  %s, %s: %s. To take it off: outpost approve\n", one.Name, one.Product, one.Doing.Text)
			}
		}
		a.sayEarlier(said.State)
		if is := said.State.Update; is.Kind != "" {
			if is.Check == update.Checking { // what is known is enough here
				is.Check = ""
			}
			line := "\n" + strings.TrimSuffix(view.UpdateText(is), ".") + "."
			if view.UpdateOffered(is) {
				line += " To update now, run: outpost update"
			}
			fmt.Fprintln(a.Out, line)
		}
	}
	fmt.Fprintf(a.Out, "\n%s\n\n", a.folderLine(now))
	a.show(now)
	fmt.Fprintf(a.Out, "\nSettings: %s\nLog:      %s\n", a.Store.File(), a.Store.Log())
	a.lacking(ctx, now)
	return nil
}

// lookForNewer asks for a newer version while "status" says the rest. What it gives is empty when there is none, or when that can't be seen,
// such as without a connection.
func (a App) lookForNewer(ctx context.Context) <-chan string {
	found := make(chan string, 1)
	if a.Newest == nil || newest.FromSource(a.Version) {
		found <- ""
		return found
	}
	go func() {
		latest, err := a.Newest(ctx)
		if err != nil || !newest.Newer(latest, a.Version) {
			latest = ""
		}
		found <- latest
	}()
	return found
}

func (a App) sayNewer(found <-chan string) {
	if latest := <-found; latest != "" {
		fmt.Fprintf(a.Out, "\nThere is a newer version: %s. See %s/tag/v%s\n", latest, newest.Releases, latest)
	}
}

// connection reports each product independently: a reachable link says nothing about the other links.
func connection(s control.State) string {
	var lines []string
	seen := map[string]bool{}
	connections, all := s.Connections, linkedIn(s)
	if len(connections) == 0 && s.ProductAccess != nil {
		connections = []control.ProductAccess{*s.ProductAccess}
	}
	for _, p := range connections {
		seen[p.ID] = true
		line := p.Name + ": " + stateOf(p)
		if p.Active && p.CanAllow && !p.Allowed {
			line += ". " + waiting(linked{id: p.ID, name: p.Name}, all)
		}
		lines = append(lines, line)
	}
	// Legacy folders stay visible while their product key is reviewed. An account alone is never a product.
	if s.Legacy {
		for _, p := range s.Settings.Products {
			if !seen[p.ID] {
				lines = append(lines, p.Name+": "+connectionState(s.Link)+" (shared connection)")
				seen[p.ID] = true
			}
		}
	}
	for _, p := range s.Upgrades {
		if !seen[p.ID] {
			state := "Upgrade available"
			if !p.Ready {
				state = "Upgrade pending"
			}
			if p.Why != "" {
				state += ": " + p.Why
			}
			lines = append(lines, p.Name+": "+state)
		}
	}
	if len(lines) == 0 {
		return "No product connection. Open Outpost settings to connect a product, or run: outpost products --connect CODE"
	}
	slices.Sort(lines)
	return "Products:\n  " + strings.Join(lines, "\n  ")
}

func connectionState(status link.Status) string {
	switch status.State {
	case link.Connected:
		return "Connected"
	case link.Connecting:
		return "Connecting"
	case link.LoggedOut:
		return "Not connected; connect this product in Outpost settings, or with: outpost products --connect CODE"
	case link.TooOld:
		return "Not connected: " + status.Why
	case link.Pausing:
		return "Not connected, trying again: " + status.Why
	}
	return "Not running"
}
