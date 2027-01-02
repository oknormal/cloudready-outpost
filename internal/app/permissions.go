package app

import (
	"cmp"
	"context"
	"errors"
	"flag"
	"fmt"
	"slices"
	"strings"

	desk "github.com/oknormal/cloudready-outpost/internal/computer"
	"github.com/oknormal/cloudready-outpost/internal/filter"
	"github.com/oknormal/cloudready-outpost/internal/local"
	"github.com/oknormal/cloudready-outpost/internal/memory"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
	"github.com/oknormal/cloudready-outpost/internal/view"
)

// choices adds the flags for the permissions and the sandbox. They only change what they are given for. When they are for one person, other values can be
// right, which SetFor knows.
func (a App) choices(set *flag.FlagSet, into *[]settings.Wanted, person bool) {
	for _, c := range settings.Choices {
		set.Func(c.Flag, fmt.Sprintf("%s: %s", c.Label, c.Words()), func(value string) error {
			if person {
				*into = append(*into, settings.Wanted{Setting: c.Flag, Value: value})
				return nil
			}
			if err := want(into, c.Flag)(value); err != nil || c.Flag != settings.GraphicsCard || value != string(protocol.Allow) {
				return err
			}
			return a.canOpenCard()
		})
	}
	if !person {
		set.Func(settings.OtherBrowser, "How agents start your own browser and connect to it, for --preferred-browser other", want(into, settings.OtherBrowser))
	}
	set.Func(settings.TheLimit, fmt.Sprintf("How many agents can run at a time, yours and those of others: 1 to %d", protocol.MaxAgentLimit), want(into, settings.TheLimit))
	set.Func(settings.TheSandbox, "Keep agents in the folder of Outpost: on, off", want(into, settings.TheSandbox))
}

// canOpenCard says why the graphics card can't be opened to agents here, if it can't.
func (a App) canOpenCard() error {
	there, closes := false, false
	if a.Graphics != nil && !noSandbox() {
		there, closes = a.Graphics()
	}
	switch {
	case !there:
		return errors.New("no graphics card was found here")
	case !closes:
		return errors.New("the sandbox doesn't close the graphics card here, so there is nothing to allow")
	}
	return nil
}

// ---- permissions

func (a App) permissions(ctx context.Context, arguments []string) error {
	var changes []settings.Wanted
	var restart, users, asOthers *bool
	var user string
	person := slices.ContainsFunc(arguments, func(one string) bool {
		name, _, _ := strings.Cut(strings.TrimLeft(one, "-"), "=")
		return name == "user" && one != name
	})
	if _, err := a.flags("permissions", arguments, func(set *flag.FlagSet) {
		a.choices(set, &changes, person)
		set.StringVar(&user, "user", "", "Only for the agents of this other person, by the name or the id. Then --push-main and --deploy are runner, person or never, and what others can't have for themselves can't be changed")
		users = set.Bool("users", false, "Show who else can use this Outpost, and who has permissions of their own")
		asOthers = set.Bool("as-others", false, "With --user: the person has no permissions of their own any more")
		restart = set.Bool("restart", false, "Restart the agents that still have earlier settings. They pick up where they left off")
	}); err != nil {
		return err
	}
	switch {
	case *users && (person || *asOthers || *restart || len(changes) > 0):
		return errors.New("--users only shows who there is. It goes with nothing else")
	case *asOthers && (!person || len(changes) > 0):
		return errors.New("--as-others needs --user, and goes with no other change")
	case *users:
		return a.users()
	case person:
		return a.permissionsOf(user, changes, *asOthers, *restart)
	}
	now, err := a.Store.Load()
	if err != nil {
		return err
	}
	if len(changes) == 0 && *restart {
		return a.restart()
	}
	if len(changes) == 0 {
		a.show(now)
		if said, err := local.Ask(a.Store.Socket(), local.Look, "", false); err == nil {
			a.sayEarlier(said.State)
		}
		return nil
	}
	before := now
	if now, err = a.Store.Change(func(s *settings.Settings) error {
		wrong := s.Make(changes, sandboxOf)
		return a.counts(*s, wrong)
	}); err != nil {
		return err
	}
	said := make([]string, len(changes))
	for i, one := range changes {
		said[i] = one.String()
	}
	a.journal().Write("Changed the permissions: %s", strings.Join(said, " "))
	a.show(now)
	a.advise(now)
	a.lacking(ctx, now)
	if *restart {
		err = a.restart()
	} else {
		err = a.changed()
	}
	if err != nil {
		return err
	}
	if before.NeedsLogins() && before.Permissions.Deploy == now.Permissions.Deploy {
		return nil
	}
	return a.offer(ctx, now)
}

// counts says where permissions count, before they are saved: there are none for each product. It gives back what is wrong with them.
func (a App) counts(in settings.Settings, wrong error) error {
	if wrong != nil || len(in.Products) < 2 {
		return wrong
	}
	names := make([]string, len(in.Products))
	for i, p := range in.Products {
		names[i] = p.Name
	}
	fmt.Fprintf(a.Out, "This counts in all products that use this Outpost: %s\n\n", strings.Join(names, ", "))
	return nil
}

// restart starts the agents again that have earlier settings, and doesn't wait for them.
func (a App) restart() error {
	before, err := a.poked()
	if before == nil {
		return err
	}
	said, err := local.Ask(a.Store.Socket(), local.Restart, "", false)
	if err != nil {
		return err
	}
	if said.Failed != "" {
		return errors.New(said.Failed)
	}
	n := 0
	for _, one := range said.State.Agents {
		if one.Restarting {
			n++
		}
	}
	if n == 0 {
		fmt.Fprintln(a.Out, "\nAll agents have these settings.")
		return nil
	}
	fmt.Fprintf(a.Out, "\nRestarting %s, one after the other. To see how they are, run: outpost status\n", view.Number(n, "agent"))
	return nil
}

// ---- limit

func (a App) limit(_ context.Context, arguments []string) error {
	var wanted *string
	if len(arguments) > 0 && !strings.HasPrefix(arguments[0], "-") {
		wanted, arguments = &arguments[0], arguments[1:]
	}
	if _, err := a.flags("limit", arguments, nil); err != nil {
		return err
	}
	now, err := a.Store.Load()
	if err != nil {
		return err
	}
	if wanted != nil {
		one := []settings.Wanted{{Setting: settings.TheLimit, Value: *wanted}}
		if now, err = a.Store.Change(func(s *settings.Settings) error { return s.Make(one, sandboxOf) }); err != nil {
			return err
		}
		a.journal().Write("Changed the agent limit to %d", now.AgentLimit)
	}
	fmt.Fprintf(a.Out, "Agent limit: %d\n", now.AgentLimit)
	if wanted == nil {
		return nil
	}
	fmt.Fprintln(a.Out, "This counts at once. Agents that run aren't stopped: while there are more, no new one starts.")
	return a.poke()
}

// ---- memory

func (a App) memory(_ context.Context, arguments []string) error {
	wanted := ""
	for len(arguments) > 0 && !strings.HasPrefix(arguments[0], "-") { // "24 GB" are two
		wanted, arguments = strings.TrimSpace(wanted+" "+arguments[0]), arguments[1:]
	}
	if _, err := a.flags("memory", arguments, nil); err != nil {
		return err
	}
	now, err := a.Store.Load()
	if err != nil {
		return err
	}
	if wanted != "" {
		if now, err = a.Store.Change(func(s *settings.Settings) error { return s.SetMemoryLimit(wanted) }); err != nil {
			return err
		}
		a.journal().Write("Changed the memory limit to %s", cmp.Or(now.MemoryLimit, settings.Automatic))
	}
	fmt.Fprintf(a.Out, "Memory of all agents together: %s\n", a.memoryLine(now))
	if said, err := local.Ask(a.Store.Socket(), local.Look, "", false); err == nil && said.State.Memory.Total > 0 && wanted == "" {
		m := said.State.Memory
		fmt.Fprintf(a.Out, "They use %s now.\n", memory.Text(m.Use))
		if m.On() && !m.Fixed {
			fmt.Fprintf(a.Out, "%s\n", view.NotFixed)
		}
	}
	if wanted == "" {
		return nil
	}
	fmt.Fprintln(a.Out, "This counts at once, also for agents that run. With less than they use now, their largest commands end.")
	return a.poke()
}

// memoryLine says what the limit is on this computer.
func (a App) memoryLine(s settings.Settings) string {
	total, _, err := desk.Memory()
	l := s.Memory(total)
	switch {
	case s.MemoryLimit == settings.Off:
		return "No limit"
	case err != nil || !l.On():
		return "No limit, because this system doesn't say how much memory it has"
	}
	text := fmt.Sprintf("%s of %s, and %s for each", memory.Text(l.All), memory.Text(total), memory.Text(l.Each))
	if s.MemoryLimit == "" {
		text += " (automatic)"
	}
	return text
}

// ---- websites

func (a App) websites(_ context.Context, arguments []string) error {
	var changes []settings.Wanted
	wants := func(setting string) func(string) error {
		return func(text string) error {
			changes = append(changes, settings.Wanted{Setting: setting, Value: text})
			return nil
		}
	}
	var refused bool
	if _, err := a.flags("websites", arguments, func(set *flag.FlagSet) {
		set.BoolVar(&refused, "refused", false, "Show the websites that agents couldn't open")
		set.Func("add", "A website that agents may reach, such as example.com, or *.example.com for all below it", wants(settings.AddsWebsite))
		set.Func("remove", "A website that they may not reach any more", wants(settings.RemovesWebsite))
	}); err != nil {
		return err
	}
	if refused && len(changes) == 0 {
		return a.refused()
	}
	now, err := a.Store.Load()
	if err != nil {
		return err
	}
	if len(changes) > 0 {
		if now, err = a.Store.Change(func(s *settings.Settings) error { return s.Make(changes, sandboxOf) }); err != nil {
			return err
		}
		for _, one := range changes {
			entry, _ := filter.Entry(one.Value)
			line := map[string]string{settings.AddsWebsite: "Added ", settings.RemovesWebsite: "Removed "}[one.Setting] + entry
			a.journal().Write("%s, for the websites that agents may reach", line)
			fmt.Fprintf(a.Out, "%s. This counts at once, also for agents that run.\n", line)
		}
	} else {
		for _, w := range now.Websites {
			fmt.Fprintln(a.Out, w)
		}
	}
	if now.Permissions.Internet != protocol.Listed || now.Sandbox == protocol.SandboxOff || noSandbox() {
		fmt.Fprintln(a.Out, "\nThe list doesn't count now. It does with the sandbox on, and with: outpost permissions --internet listed")
	}
	if len(changes) > 0 {
		return a.poke()
	}
	return nil
}

func (a App) show(s settings.Settings) {
	line := func(label, value string) { fmt.Fprintf(a.Out, "  %-50s %s\n", label, value) }
	fmt.Fprintln(a.Out, "What agents may do:")
	for _, c := range settings.Choices {
		if !c.InSandbox() && !c.OfBrowser() {
			if !noSandbox() {
				c = c.With(s.Sandbox)
			}
			line(c.Label, c.Word(c.Get(s)))
		}
	}
	line("Agents at a time, yours and those of others", fmt.Sprint(s.AgentLimit))
	line("Memory of all agents together", a.memoryLine(s))
	fmt.Fprintln(a.Out, "Sandbox:")
	on := "On"
	if noSandbox() {
		on = "No sandbox on this system"
	} else if s.Sandbox == protocol.SandboxOff {
		on = "Off: they work in all of your projects, and the ones below don't count"
	}
	line("Keep agents in the folder of Outpost", on)
	for _, c := range settings.Choices {
		if c.InSandbox() && (c.Flag != settings.GraphicsCard || c.Get(s) == protocol.Allow || a.canOpenCard() == nil) {
			line(c.Label, c.Word(c.Get(s)))
		}
	}
	fmt.Fprintln(a.Out, "Browser of agents:")
	for _, c := range settings.Choices {
		if c.OfBrowser() {
			line(c.Label, c.Word(c.Get(s)))
		}
	}
	for text := range strings.Lines(s.Browser.Other) {
		fmt.Fprintf(a.Out, "    > %s\n", strings.TrimRight(text, "\n"))
	}
	if lacks := a.noBrowser(s); lacks != "" {
		fmt.Fprintf(a.Out, "  %s\n", lacks)
	}
}

// noBrowser says why agents have no browser although they may use one, or nothing.
func (a App) noBrowser(s settings.Settings) string {
	switch b := s.Browser; {
	case b.Use != protocol.Allow:
		return ""
	case b.Closed(sandboxOf(s)):
		return "The other browser only works with the sandbox off. It is on now. " + view.BrowserClosed + "\n  Run: outpost permissions --preferred-browser headless"
	case b.Preferred == settings.Other:
		return ""
	case a.Browser == nil:
		return "Outpost can’t start a browser for agents on this system."
	default:
		return a.Browser(b.Preferred)
	}
}
