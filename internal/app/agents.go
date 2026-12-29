package app

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"slices"
	"strings"

	"mvdan.cc/sh/v3/syntax"

	"github.com/oknormal/cloudready-outpost/internal/ask"
	"github.com/oknormal/cloudready-outpost/internal/control"
	"github.com/oknormal/cloudready-outpost/internal/keep"
	"github.com/oknormal/cloudready-outpost/internal/local"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/sandbox"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

const agentsUsage = `Run it as one of these:
  outpost agents
  outpost agents add NAME [--login FOLDER] -- COMMAND
  outpost agents on NAME
  outpost agents off NAME
  outpost agents remove NAME`

// agents shows which agents this computer has, and changes that.
func (a App) agents(ctx context.Context, arguments []string) error {
	if len(arguments) == 0 {
		return a.showAgents()
	}
	do, rest := arguments[0], arguments[1:]
	switch do {
	case "add":
		return a.addAgent(ctx, rest)
	case "on", "off", "remove":
		if len(rest) != 1 {
			return errors.New("which agent is missing. " + agentsUsage)
		}
		return a.changeAgent(do, rest[0])
	case "-h", "--help", "help":
		fmt.Fprintln(a.Out, agentsUsage)
		return nil
	}
	return fmt.Errorf("there is nothing called %q. %s", do, agentsUsage)
}

// addAgent takes any command. The person sees all of it before it is saved, also when it was typed: with the sandbox off, an agent could have typed it.
func (a App) addAgent(ctx context.Context, arguments []string) error {
	i := slices.Index(arguments, "--")
	if i < 0 || len(arguments[:i]) == 0 || strings.HasPrefix(arguments[0], "-") {
		return errors.New("the name or the command is missing. " + agentsUsage)
	}
	name, command, login := arguments[0], arguments[i+1:], ""
	if _, err := a.flags("agents add", arguments[1:i], func(set *flag.FlagSet) {
		set.StringVar(&login, "login", "", "The folder with its login and settings, such as ~/.quill. It is needed with the sandbox")
	}); err != nil {
		return err
	}
	now, err := a.Store.Load()
	if err != nil {
		return err
	}
	kind, err := a.Store.NewKind(name, settings.WayACP, command, login, a.Folder)
	if err != nil {
		return err
	}
	known, err := a.Store.Kinds()
	if err != nil {
		return err
	}
	if same := func(k settings.Kind) bool { return k.ID == kind.ID || strings.EqualFold(k.Name, kind.Name) }; slices.ContainsFunc(known, same) {
		return fmt.Errorf("there is an agent with the name %q already. To change it, remove it first: outpost agents remove %s", kind.Name, kind.ID)
	}
	text, err := adding(kind, now)
	if err != nil {
		return err
	}
	yes, err := a.decide(ctx, ask.Question{Title: "Add this program as an agent?", Text: text, Yes: "Add", No: "No", Exact: true})
	if err != nil {
		return err
	}
	if !yes {
		return errors.New("cancelled. Nothing was changed")
	}
	if _, err := a.Store.ChangeKinds(func(all []settings.Kind) ([]settings.Kind, error) { return append(all, kind), nil }); err != nil {
		return err
	}
	a.journal().Write("Added the agent %s: %s", kind.Name, line(kind.Command))
	fmt.Fprintf(a.Out, "%s is added. You can choose it for a new chat in CloudReady.\n", kind.Name)
	return a.poke()
}

// adding is what the person agrees to: the whole command first, and then what it can open.
func adding(k settings.Kind, now settings.Settings) (string, error) {
	said := line(k.Command)
	if len([]rune(said)) > protocol.MaxExact {
		return "", errors.New("the command is too long to be shown. Put it in a program of its own")
	}
	parts := []string{said, "This was entered in a terminal on this computer, by you or by a program. Outpost will run it for your chats, as " + k.Name + "."}
	switch {
	case noSandbox():
		parts = append(parts, "There is no sandbox on this system, so it can open whatever you can.")
	case now.Sandbox == protocol.SandboxOff:
		parts = append(parts, "The sandbox is off, so it can open whatever you can.")
	case len(k.Login) > 0:
		parts = append(parts, fmt.Sprintf("In the sandbox, it can open and change all that is in %s, and no other login.", shown(k.Login)))
	default:
		parts = append(parts, "In the sandbox, it can open no login, also not its own. Name the folder of that with --login.")
	}
	if now.Sandbox == protocol.SandboxOn && now.InFolders(k.Command[0]) {
		parts = append(parts, "The program is in a folder where agents work, so one of them could change it.")
	}
	if now.Sandbox == protocol.SandboxOn {
		_, _, open, err := sandbox.Program(k.Command[0])
		if err != nil {
			return "", err
		}
		usual := sandbox.Programs()
		open = slices.DeleteFunc(open, func(path string) bool {
			return path == k.Command[0] || slices.ContainsFunc(usual, func(folder string) bool { return keep.Within(path, folder) })
		})
		if len(open) > 0 {
			parts = append(parts, fmt.Sprintf("It runs with what is in %s, so its commands can read all of that too.", shown(open)))
		}
	}
	return strings.Join(parts, "\n\n"), nil
}

// line writes a command so that nobody can take two words for one, and nothing in it is invisible.
func line(words []string) string {
	said := make([]string, len(words))
	for i, word := range words {
		quoted, err := syntax.Quote(word, syntax.LangBash)
		if err != nil { // it has a zero byte in it, which no command can have
			quoted = fmt.Sprintf("%q", word)
		}
		said[i] = quoted
	}
	return strings.Join(said, " ")
}

func (a App) changeAgent(do, name string) error {
	var said string
	if _, err := a.Store.ChangeKinds(func(all []settings.Kind) ([]settings.Kind, error) {
		i := slices.IndexFunc(all, func(k settings.Kind) bool { return k.ID == name || strings.EqualFold(k.Name, name) })
		if i < 0 {
			return nil, fmt.Errorf("there is no agent %q. \"outpost agents\" lists them", name)
		}
		k := &all[i]
		switch do {
		case "on":
			k.On, said = true, k.Name+" is on"
		case "off":
			k.On, said = false, k.Name+" is off, so no new chat gets it"
		case "remove":
			if k.Way == settings.WayOwn {
				return nil, fmt.Errorf("%s is known to Outpost, so it can only be turned off: outpost agents off %s", k.Name, k.ID)
			}
			said = k.Name + " is removed. Its program, its login and its settings are as they were"
			all = slices.Delete(all, i, i+1)
		}
		return all, nil
	}); err != nil {
		return err
	}
	a.journal().Write("%s", said)
	fmt.Fprintf(a.Out, "%s.\n", said)
	return a.poke()
}

func (a App) showAgents() error {
	all, err := a.Store.Kinds()
	if err != nil {
		return err
	}
	var now control.State
	if said, err := local.Ask(a.Store.Socket(), local.Look, "", false); err == nil {
		now = said.State
	}
	fmt.Fprintln(a.Out, "The agents on this computer:")
	for _, k := range all {
		state := "off"
		if k.On {
			state = "on"
			if i := slices.IndexFunc(now.Kinds, func(told protocol.Kind) bool { return told.ID == k.ID }); i >= 0 {
				state = map[protocol.KindState]string{protocol.Ready: "ready", protocol.NeedsLogin: "not logged in", protocol.AtLimit: "at its usage limit", protocol.CantStart: "can't start"}[now.Kinds[i].State]
			}
			if k.First {
				state += ", starts new chats"
			}
		}
		fmt.Fprintf(a.Out, "  %s: %s\n", k.Name, state)
		if len(k.Command) > 0 {
			fmt.Fprintf(a.Out, "    %s\n", line(k.Command))
		}
		if len(k.Login) > 0 {
			fmt.Fprintf(a.Out, "    Its login: %s\n", shown(k.Login))
		}
	}
	fmt.Fprintln(a.Out, "\nAdd any other one with: outpost agents add NAME --login FOLDER -- COMMAND")
	return nil
}
