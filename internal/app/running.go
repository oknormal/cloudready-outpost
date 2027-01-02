package app

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"strconv"
	"strings"

	"github.com/oknormal/cloudready-outpost/internal/control"
	"github.com/oknormal/cloudready-outpost/internal/local"
	"github.com/oknormal/cloudready-outpost/internal/view"
)

// calledAs is the name of an agent in "outpost status", which is also how a command names it.
func calledAs(one control.Agent) string {
	switch {
	case one.Called != "":
		return one.Called
	case one.By != "":
		return control.Whose(one.By)
	case one.Name == "":
		return "New chat"
	}
	return one.Name
}

// stopSome stops all agents, or the one with a name or number, while Outpost goes on. It asks nothing, as in the window.
func (a App) stopSome(all bool, which string) error {
	s, err := a.told(local.Look, "", false)
	if err != nil {
		return err
	}
	if all && len(s.Agents) == 0 {
		fmt.Fprintln(a.Out, "No agent runs here.")
		return nil
	}
	if all {
		if _, err := a.told(local.StopAgents, "", false); err != nil {
			return err
		}
		fmt.Fprintln(a.Out, "All agents are stopped. Outpost goes on, so new chats can still start one.")
		return nil
	}
	var found []int
	for i, one := range s.Agents {
		if strings.EqualFold(calledAs(one), which) {
			found = append(found, i)
		}
	}
	if n, err := strconv.Atoi(which); err == nil && len(found) == 0 && n > 0 && n <= len(s.Agents) {
		found = []int{n - 1}
	}
	switch {
	case len(found) == 0:
		return fmt.Errorf("no agent here is called %q. \"outpost status\" shows their names and numbers", which)
	case len(found) > 1:
		return fmt.Errorf("%d agents are called %q. Take one by its number in \"outpost status\"", len(found), which)
	}
	one := s.Agents[found[0]]
	if _, err := a.told(local.StopAgent, one.Start, false); err != nil {
		return err
	}
	fmt.Fprintf(a.Out, "Stopped: %s, %s in %s\n", calledAs(one), one.Product, one.Folder)
	return nil
}

// refused shows what agents couldn't open, as the window does.
func (a App) refused() error {
	s, err := a.told(local.Look, "", false)
	if err != nil {
		return err
	}
	refused := view.Of(s).Settings.Refused
	if len(refused) == 0 {
		fmt.Fprintln(a.Out, "No website was refused to an agent that runs now.")
		return nil
	}
	for _, name := range refused {
		fmt.Fprintln(a.Out, name)
	}
	fmt.Fprintln(a.Out, "\nTo let agents reach one: outpost websites --add NAME")
	return nil
}

// migrate shows the agents in terminals, and moves the chat of one to Outpost. CloudReady only offers that for products of the account.
func (a App) migrate(_ context.Context, arguments []string) error {
	which := ""
	if len(arguments) > 0 && !strings.HasPrefix(arguments[0], "-") {
		which, arguments = arguments[0], arguments[1:]
	}
	if _, err := a.flags("migrate", arguments, func(*flag.FlagSet) {}); err != nil {
		return err
	}
	s, err := a.told(local.Look, "", false)
	if err != nil {
		return err
	}
	if len(s.Terminals) == 0 {
		fmt.Fprintln(a.Out, "No agent in a terminal was found that can move to Outpost.")
		return nil
	}
	if which == "" {
		for i, t := range s.Terminals {
			line := fmt.Sprintf("  %d  %s", i+1, t.Folder)
			if t.Asked {
				line += ": moves once it has finished its task"
			}
			fmt.Fprintln(a.Out, line)
		}
		fmt.Fprintln(a.Out, "\nTo move one, run: outpost migrate NUMBER\nIt writes a handoff, and an agent of Outpost continues in the same chat.")
		return nil
	}
	n, err := strconv.Atoi(which)
	if err != nil || n < 1 || n > len(s.Terminals) {
		return fmt.Errorf("there is no number %q. \"outpost migrate\" shows them", which)
	}
	if t := s.Terminals[n-1]; t.Asked {
		fmt.Fprintf(a.Out, "The agent in %s moves already, once it has finished its task.\n", t.Folder)
		return nil
	}
	said, err := local.Ask(a.Store.Socket(), local.Migrate, s.Terminals[n-1].Hash, false)
	if err != nil {
		return err
	}
	if !said.Done {
		return errors.New("that agent isn't there any more")
	}
	fmt.Fprintf(a.Out, "The agent in %s moves to Outpost once it has finished its task.\n", s.Terminals[n-1].Folder)
	return nil
}
