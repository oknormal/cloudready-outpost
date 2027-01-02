package app

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/ask"
	"github.com/oknormal/cloudready-outpost/internal/control"
	"github.com/oknormal/cloudready-outpost/internal/known"
	"github.com/oknormal/cloudready-outpost/internal/local"
	"github.com/oknormal/cloudready-outpost/internal/paths"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/sandbox"
	"github.com/oknormal/cloudready-outpost/internal/settings"
	"github.com/oknormal/cloudready-outpost/internal/view"
	"github.com/oknormal/cloudready-outpost/internal/window"
)

const agentsUsage = `Run it as one of these:
  outpost agents
  outpost agents add NAME [--login FOLDER] -- COMMAND
  outpost agents test NAME
  outpost agents first NAME
  outpost agents on NAME [-y | --yes]
  outpost agents off NAME
  outpost agents remove NAME

COMMAND is one that speaks the Agent Client Protocol (ACP), or one that takes a message and prints the answer. An agent
of the second kind can only reply. Write {message} where the message goes, or {input} at the end when the program reads
it. Without that, the test finds it out.

For a detected known agent, -y or --yes skips only the add confirmation. Tests and permission questions still apply.
Custom commands must be added with approval using "agents add".

Set up the agent first in a terminal on the Outpost machine, assuming it has no browser or desktop. Use its documented
device login or another supported headless method. COMMAND starts the agent after setup; it is not a login command.`

// agents shows which agents this computer has, and changes that.
func (a App) agents(ctx context.Context, arguments []string) error {
	if len(arguments) == 0 {
		return a.showAgents()
	}
	do, rest := arguments[0], arguments[1:]
	switch do {
	case "add":
		return a.addAgent(ctx, rest)
	case "on":
		// Accept the flags before or after NAME.
		if len(rest) > 0 && !strings.HasPrefix(rest[0], "-") {
			rest = append(slices.Clone(rest[1:]), rest[0])
		}
		set := flag.NewFlagSet("agents on", flag.ContinueOnError)
		set.SetOutput(a.Out)
		var yes bool
		set.BoolVar(&yes, "y", false, "Skip only the add confirmation for a detected known agent")
		set.BoolVar(&yes, "yes", false, "Skip only the add confirmation for a detected known agent")
		if err := set.Parse(rest); err != nil {
			return err
		}
		if set.NArg() != 1 {
			return errors.New("name exactly one agent. " + agentsUsage)
		}
		return a.changeAgent(ctx, do, set.Arg(0), yes)
	case "off", "remove", "test", "first":
		if len(rest) != 1 {
			return errors.New("which agent is missing. " + agentsUsage)
		}
		if do == "test" {
			return a.testAgent(ctx, rest[0])
		}
		return a.changeAgent(ctx, do, rest[0], false)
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
	if kind, err = known.Typed(kind); err != nil {
		return err
	}
	all, err := a.Store.Kinds()
	if err != nil {
		return err
	}
	if same := func(k settings.Kind) bool { return k.ID == kind.ID || strings.EqualFold(k.Name, kind.Name) }; slices.ContainsFunc(all, same) {
		return fmt.Errorf("there is an agent with the name %q already. To change it, remove it first: outpost agents remove %s", kind.Name, kind.ID)
	}
	return a.takes(ctx, kind, now, false)
}

// takes confirms adding an agent unless explicitly approved, then uses the usual tests. Only one program can start agents.
func (a App) takes(ctx context.Context, kind settings.Kind, now settings.Settings, yes bool) error {
	if err := control.Fits(kind, now.Sandbox); err != nil {
		return err
	}
	text, err := adding(kind, now)
	if err != nil {
		return err
	}
	_, gone := local.Ask(a.Store.Socket(), local.Look, "", false)
	q := ask.Question{Title: "Add this program as an agent?", Text: text, Yes: "Test it", No: "No", Exact: true}
	if gone == nil {
		q.Text += "\n\nChoose “Test it” to run the command shown above now. Outpost checks that it starts and responds. If it passes, Outpost enables " + kind.Name + " for CloudReady chats."
	} else {
		q.Yes = "Add it"
		q.Text += "\n\nOutpost is not running. Choose “Add it” to save the command shown above for " + kind.Name + ". Outpost will test it before its first CloudReady chat."
	}
	q.Text += " Choose “No” to cancel."
	if !yes {
		yes, err = a.decide(ctx, q)
		if err != nil {
			return err
		}
	}
	if !yes {
		return errors.New("cancelled. Nothing was changed")
	}
	if gone == nil {
		said, err := local.TestNew(a.Store.Socket(), kind)
		if err := a.follow(ctx, said, err); err != nil {
			return err
		}
		fmt.Fprintf(a.Out, "\n%s is turned on. You can choose it for a new chat in CloudReady.\n", kind.Name)
		return nil
	}
	kind.On = true
	if _, err := a.Store.ChangeKinds(func(all []settings.Kind) ([]settings.Kind, error) { return append(all, kind), nil }); err != nil {
		return err
	}
	a.journal().Write("Added the agent %s: %s", kind.Name, settings.Line(kind.Command))
	fmt.Fprintf(a.Out, "%s is added. It is tested before its first chat.\n", kind.Name)
	return a.poke()
}

// testAgent tests one of the list, and never one that nobody said yes to.
func (a App) testAgent(ctx context.Context, name string) error {
	all, err := a.Store.Kinds()
	if err != nil {
		return err
	}
	i := slices.IndexFunc(all, func(k settings.Kind) bool { return k.ID == name || strings.EqualFold(k.Name, name) })
	if i < 0 {
		if k := a.found(all, name); k != nil {
			return fmt.Errorf("%s isn't turned on yet. This tests it first: outpost agents on %s", k.Name, k.ID)
		}
		return fmt.Errorf("there is no agent %q. \"outpost agents\" lists them", name)
	}
	said, err := local.Ask(a.Store.Socket(), local.Test, all[i].ID, false)
	return a.follow(ctx, said, err)
}

// follow says how a test goes on that just began, asks what it asks, and says what came of it. An agent that can't be used is an error.
func (a App) follow(ctx context.Context, said local.Said, err error) error {
	if errors.Is(err, local.ErrNotRunning) {
		return errors.New("Outpost isn't running, and only that can test an agent. Start it with: outpost start")
	}
	if err != nil {
		return err
	}
	if said.Failed != "" {
		return errors.New(said.Failed)
	}
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	progress := newTestProgress(a.Out)
	defer progress.clear()
	id, doing := "", ""
	for {
		t := said.State.Trial
		if t == nil || id != "" && t.ID != id {
			return errors.New("the test was ended in the window of Outpost")
		}
		id = t.ID
		if t.Step == control.Asking {
			progress.clear()
		} else {
			progress.show(view.TestOf(*t, said.State).Checks)
		}
		switch t.Step {
		case control.Testing:
			if len(t.Checks) == 0 && t.Doing != doing {
				doing = t.Doing
				fmt.Fprintln(a.Out, doing)
			}
		case control.Asking:
			q := view.TestOf(*t, said.State)
			yes, err := a.decide(ctx, ask.Question{Title: q.Title, Text: "It wanted to open that during its test, and your settings only allow some websites.", Yes: "Allow", No: "Don’t allow"})
			if err != nil {
				local.Ask(a.Store.Socket(), local.EndTest, id, false)
				return err
			}
			if _, err := local.AnswerSite(a.Store.Socket(), id, t.Website, yes); err != nil {
				return err
			}
		case control.Works:
			if t.New && t.Off { // it is being turned on
				break
			}
			fallthrough
		default:
			local.Ask(a.Store.Socket(), local.EndTest, id, false)
			q := view.TestOf(*t, said.State)
			if t.Step != control.Works || slices.ContainsFunc(q.Checks, func(c window.Check) bool {
				return c.State == "asked" || c.State == "blocked" || c.State == "failed" || c.State == "unknown"
			}) {
				if t.New && t.Step != control.Works {
					q.Texts = append(q.Texts, "After fixing setup, repeat the add or turn-on command.")
				} else {
					q.Texts = append(q.Texts, "To retry, run: outpost agents test "+t.Kind.ID)
				}
			}
			return a.result(q, t.Step == control.Works)
		}
		select {
		case <-ctx.Done():
			local.Ask(a.Store.Socket(), local.EndTest, id, false)
			return errors.New("the test was stopped")
		case <-time.After(time.Second / 5):
		}
		if said, err = local.Ask(a.Store.Socket(), local.Look, "", false); err != nil {
			return err
		}
	}
}

// result writes what a test found, as the window has it.
func (a App) result(q window.Question, works bool) error {
	fmt.Fprintf(a.Out, "\n%s.\n", strings.TrimSuffix(strings.TrimSuffix(q.Title, " Turn it on?"), "."))
	for _, f := range q.Facts {
		fmt.Fprintf(a.Out, "  %s: %s\n", f.What, f.Is)
	}
	for _, text := range append([]string{q.Wrong}, q.Texts...) {
		if text != "" {
			fmt.Fprintln(a.Out, text)
		}
	}
	if q.Said != "" {
		fmt.Fprintf(a.Out, "It said:\n%s\n", q.Said)
	}
	if !works {
		return Ended(1)
	}
	return nil
}

// found is one that is installed and not on the list, by its id or its name.
func (a App) found(all []settings.Kind, name string) *settings.Kind {
	if a.Find == nil {
		return nil
	}
	list := a.Find(all)
	if i := slices.IndexFunc(list, func(k settings.Kind) bool { return k.ID == name || strings.EqualFold(k.Name, name) }); i >= 0 {
		return &list[i]
	}
	return nil
}

// adding is what the person agrees to: the whole command first, and then what it can open.
func adding(k settings.Kind, now settings.Settings) (string, error) {
	said := settings.Line(k.Command)
	if len([]rune(said)) > protocol.MaxExact {
		return "", errors.New("the command is too long to be shown. Put it in a program of its own")
	}
	parts := []string{said, "This command was entered in a terminal on this computer, by you or by a program."}
	const unrestricted = " The command runs with your user account’s permissions and can read or change files outside your project folder."
	switch {
	case noSandbox():
		parts = append(parts, "The Outpost sandbox is unavailable on this system."+unrestricted)
	case now.Sandbox == protocol.SandboxOff:
		parts = append(parts, "The Outpost sandbox is off."+unrestricted)
	case !known.NeedsFolder(k):
		login, _ := known.Files(k)
		for i := range login {
			login[i] = filepath.Join("~", login[i])
		}
		parts = append(parts, fmt.Sprintf("In the sandbox, it can open and change all that is in %s, and no other login.", strings.Join(login, ", ")))
	default:
		parts = append(parts, "In the sandbox, it can open no login, also not its own. Name the folder of that with --login.")
	}
	program, err := known.Program(k.Command[0])
	if err != nil {
		return "", err
	}
	if now.Sandbox == protocol.SandboxOn && now.InFolders(program) {
		parts = append(parts, "The program is in a folder where agents work, so one of them could change it.")
	}
	if now.Sandbox == protocol.SandboxOn && !noSandbox() {
		_, _, open, err := sandbox.Program(program)
		if err != nil {
			return "", err
		}
		usual := sandbox.Programs()
		open = slices.DeleteFunc(open, func(path string) bool {
			return path == program || slices.ContainsFunc(usual, func(folder string) bool { return paths.Inside(folder, path) })
		})
		if len(open) > 0 {
			parts = append(parts, fmt.Sprintf("It runs with what is in %s, so its commands can read all of that too.", shown(open)))
		}
	}
	return strings.Join(parts, "\n\n"), nil
}

func (a App) changeAgent(ctx context.Context, do, name string, yes bool) error {
	if do == "on" {
		all, err := a.Store.Kinds()
		if err != nil {
			return err
		}
		if k := a.found(all, name); k != nil && !slices.ContainsFunc(all, func(k settings.Kind) bool { return k.ID == name || strings.EqualFold(k.Name, name) }) {
			if yes {
				knownAgent := known.Of(*k)
				if knownAgent == nil || knownAgent.ID != k.ID || !slices.Equal(k.Command[1:], knownAgent.Args) {
					return errors.New("-y and --yes are only for detected known agents. Custom commands need approval with: outpost agents add NAME --login FOLDER -- COMMAND")
				}
			}
			now, err := a.Store.Load()
			if err != nil {
				return err
			}
			if now.Sandbox == protocol.SandboxOn && known.NeedsFolder(*k) {
				return fmt.Errorf("Outpost doesn't know where the login of %s is, and the sandbox closes it otherwise. Name its folder: outpost agents add %s --login FOLDER -- %s", k.Name, k.ID, settings.Line(k.Command))
			}
			return a.takes(ctx, *k, now, yes)
		}
		if yes {
			return errors.New("-y and --yes are only for detected known agents. Use outpost agents on NAME without the flag for an agent already added")
		}
	}
	var was settings.Kind
	if _, err := a.Store.ChangeKinds(func(all []settings.Kind) (_ []settings.Kind, err error) {
		was, err = settings.ChangeKind(&all, name, do)
		return all, err
	}); err != nil {
		return err
	}
	said := was.Name + map[string]string{"on": " is on", "off": " is off, so no new chat gets it", "first": " is the default agent", "remove": " is removed. Its program, its login and its settings are as they were"}[do]
	a.journal().Write("%s", said)
	fmt.Fprintf(a.Out, "%s.\n", said)
	return a.poke()
}

func (a App) showAgents() error {
	all, err := a.Store.Kinds()
	if err != nil {
		return err
	}
	set, err := a.Store.Load()
	if err != nil && !errors.Is(err, settings.ErrNone) {
		return err
	}
	now := control.State{Settings: set, Sandbox: set.Sandbox}
	if said, err := local.Ask(a.Store.Socket(), local.Look, "", false); err == nil {
		now = said.State
	}
	if settings.KindOf(all, "") == nil {
		fmt.Fprintln(a.Out, "No agent is enabled. Choose one in Outpost’s Agents page, or run: outpost agents on NAME")
	}
	fmt.Fprintln(a.Out, "The agents on this computer:")
	for _, k := range all {
		doing, note := view.KindDoing(k, now)
		fmt.Fprintf(a.Out, "  %s: %s\n", k.Name, doing.Text)
		if note != "" {
			fmt.Fprintf(a.Out, "    %s\n", note)
		}
		if len(k.Command) > 0 {
			fmt.Fprintf(a.Out, "    %s\n", settings.Line(k.Command))
		}
		if len(k.Login) > 0 {
			fmt.Fprintf(a.Out, "    Its login: %s\n", shown(k.Login))
		}
	}
	if a.Find != nil {
		if found := a.Find(all); len(found) > 0 {
			fmt.Fprintln(a.Out, "\nFound here, not turned on:")
			for _, k := range found {
				fmt.Fprintf(a.Out, "  %s: outpost agents on %s\n    %s\n", k.Name, k.ID, settings.Line(k.Command))
				if agent := known.Of(k); agent != nil && agent.ID == "gemini" && known.Speaks(k) {
					fmt.Fprintln(a.Out, "    "+known.GeminiTerminalNotice)
				}
				fmt.Fprintf(a.Out, "    Ask your agent to add %s to Outpost.\n", k.Name)
			}
		}
	}
	fmt.Fprintln(a.Out, "\nChoose the default with: outpost agents first NAME")
	fmt.Fprintln(a.Out, "Add any other one with: outpost agents add NAME --login FOLDER -- COMMAND")
	fmt.Fprintln(a.Out, "Set up its login in a terminal on the Outpost machine, which may have no browser or desktop. Use its documented device login or another supported headless method. The commands above start agents after setup; they are not login commands.")
	return nil
}
