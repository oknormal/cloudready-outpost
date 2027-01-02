package view

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/control"
	"github.com/oknormal/cloudready-outpost/internal/known"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
	"github.com/oknormal/cloudready-outpost/internal/window"
)

// The answers to a test, next to Yes and No for a website.
const (
	keepIt = "keep"
	endIt  = "end"
	again  = "again"
)

// agentsOf is the page about the agents of this computer.
func agentsOf(s control.State) window.Agents {
	locked := s.Broken != "" || s.Ending
	w := window.Agents{Refreshing: s.Finding, RefreshNote: s.FoundStatus, Login: s.Sandbox == protocol.SandboxOn, Changes: !locked && (s.Trial == nil || s.Trial.Step != control.Testing && s.Trial.Step != control.Asking)}
	cant := agents.Keeps(settings.Kind{ID: "any", Name: "Any", Way: settings.WayACP, Can: protocol.Can{Asks: protocol.Does}}, s.Settings, s.Sandbox, "")
	switch {
	case cant == nil:
		w.Adds = true
		if s.Sandbox == protocol.SandboxNone {
			w.Note = "This computer has no sandbox, so nothing holds another agent in its folder. What it may do goes by what it asks."
		}
	case cant.Reason == protocol.NoSandbox:
		w.Note = "Other agents can’t run here while the sandbox is on. On a Mac it only holds the commands of an agent, not the agent itself. The sandbox is one setting for all agents, under Permissions."
	default:
		w.Note = "Other agents don’t work on this system yet."
	}
	for _, k := range s.Have {
		if !k.On {
			w.Off = append(w.Off, offered(k, w.Login, k.Way != settings.WayOwn))
			continue
		}
		one := offered(k, w.Login, k.Way != settings.WayOwn)
		one.First = k.First
		one.Doing, one.Note = KindDoing(k, s)
		w.On = append(w.On, one)
	}
	if len(w.On) == 0 {
		w.Note = strings.TrimSpace(w.Note + " No agent is enabled. Turn on the agent you want to use; the first one you enable becomes the default.")
	}
	if w.Adds {
		for _, k := range s.Found {
			w.Off = append(w.Off, offered(k, w.Login, false))
		}
	}
	if t := s.Trial; t != nil {
		q := TestOf(*t, s)
		w.Test, w.Form = &q, formOf(t.Kind)
	}
	return w
}

// offered is one that can be turned on.
func offered(k settings.Kind, sandboxed, listed bool) window.Kind {
	one := window.Kind{ID: k.ID, Name: k.Name, Added: listed, Command: settings.Line(k.Command)}
	if k.Way == settings.WayOwn {
		one.Icon = protocol.ClaudeCode
		one.Command = "claude" // Resolved on PATH at launch. Keep the stored command empty.
	} else if agent := known.Of(k); agent != nil {
		one.Icon = agent.ID
		if agent.ID == "gemini" && known.Speaks(k) {
			one.Warning = known.GeminiDesktopNotice
		}
	}
	if sandboxed && !listed && k.Way != settings.WayOwn && known.NeedsFolder(k) {
		one.Needs, one.Form = true, formOf(k)
	}
	return one
}

func formOf(k settings.Kind) *window.Typed {
	form := &window.Typed{Command: settings.Line(k.Command), Name: k.Name}
	if len(k.Login) > 0 {
		form.Login = settings.Show(k.Login[0])
	}
	return form
}

// KindDoing says how an agent of this computer is, and more about that when there is something to say.
func KindDoing(k settings.Kind, s control.State) (window.Status, string) {
	if !k.On {
		return window.Status{Text: "Off"}, ""
	}
	i := slices.IndexFunc(s.Kinds, func(told protocol.Kind) bool { return told.ID == k.ID })
	if i < 0 {
		return window.Status{Text: "On"}, ""
	}
	switch now := s.Kinds[i]; now.State {
	case protocol.NeedsLogin:
		return window.Status{Text: "Not logged in", Tone: window.Bad}, plain(known.HowToLogIn(k)) + "."
	case protocol.CantStart:
		return window.Status{Text: "Can’t start", Tone: window.Bad}, ""
	case protocol.AtLimit:
		return window.Status{Text: "At its usage limit" + until(now.Resets), Tone: window.Held}, ""
	}
	if k.Tested != nil || k.Way == settings.WayOwn {
		if cant := agents.Keeps(k, s.Settings, s.Sandbox, ""); cant != nil {
			return window.Status{Text: "Can’t start with your permissions", Tone: window.Bad}, cantKeep(cant.Permission, s)
		}
	}
	status := window.Status{Text: "Ready"}
	if k.Can.Tools == protocol.Doesnt {
		status.Text, status.Tone = "Limited", window.Held
	}
	text := status.Text
	if k.First {
		text += ", default agent"
	}
	if k.Can.Tools == protocol.Doesnt {
		text += ", only replies"
	}
	if k.Tested == nil && k.Way != settings.WayOwn {
		text += ", tested before its first chat"
	}
	status.Text = text
	return status, ""
}

// plain is a text for where nothing marks what is code.
func plain(text string) string {
	before, code, ok := strings.Cut(text, "`")
	if code, after, closed := strings.Cut(code, "`"); ok && closed {
		return before + "“" + code + "”" + after
	}
	return text
}

// until is " until 6:00 PM", or nothing when nobody knows.
func until(resets string) string {
	at, err := time.Parse(time.RFC3339, resets)
	if err != nil {
		return ""
	}
	at = at.Local()
	if now := time.Now(); at.YearDay() != now.YearDay() || at.Year() != now.Year() {
		return " until " + at.Format("Mon, Jan 2, 3:04 PM")
	}
	return " until " + at.Format("3:04 PM")
}

// cantKeep names the permission that an agent can't be held to.
func cantKeep(of protocol.Asked, s control.State) string {
	said := "It doesn’t ask before edits and commands."
	if name := settings.Name(of); name != "" {
		word := "Never"
		if s.Settings.Of(of) == protocol.Ask {
			word = "Ask"
		}
		said += fmt.Sprintf(" “%s” is set to %s.", name, word)
	}
	return said
}

// TestOf is what the person sees of a test. Its id is another one at each step, so an answer only counts for what was shown.
func TestOf(t control.Trial, s control.State) window.Question {
	name := t.Kind.Name
	q := window.Question{ID: strings.TrimSuffix(fmt.Sprintf("%s %s %s", t.ID, t.Step, t.Website), " "), Exact: settings.Line(t.Kind.Command)}
	for _, c := range t.Checks {
		if len(c.Commands) > 0 {
			check := window.Check{ID: c.ID, Label: c.Label, State: c.State}
			if limitation(c) {
				check.Detail = agentHelp(agents.TestCheck{ID: c.ID, State: c.State}, t.Step, t.Kind)
				check.Prompt = improvementPrompt(c, t.Kind)
			}
			for _, row := range c.Commands {
				check.Commands = append(check.Commands, window.Check{Label: row.Label, State: row.State, PolicyOnly: row.PolicyOnly})
			}
			q.Checks = append(q.Checks, check)
			continue
		}
		q.Checks = append(q.Checks, window.Check{ID: c.ID, Label: c.Label, State: c.State, Detail: agentHelp(c, t.Step, t.Kind), Prompt: improvementPrompt(c, t.Kind)})
	}
	q.Problems = testProblems(t)
	cancel := window.Choice{Value: endIt, Label: "Cancel", Link: true}
	change := window.Choice{Value: window.ChangeIt, Label: "Change the command"}
	switch t.Step {
	case control.Testing:
		q.Title = "Testing " + name + " …"
		q.Exact = ""
		q.Texts = []string{"Testing in a temporary folder. Your project files stay untouched."}
		if len(q.Checks) == 0 {
			q.Checks = []window.Check{{ID: "start", Label: "Start the agent", State: "active"}}
		}
		q.Answers = []window.Choice{{Value: endIt, Label: "Stop the test", Link: true}}
	case control.Asking:
		q.Exact = ""
		q.Title = fmt.Sprintf("%s needs %s. Allow it for %s?", name, t.Website, name)
		q.Answers = []window.Choice{{Value: No, Label: "Don’t allow"}, {Value: Yes, Label: "Allow", Main: true}}
	case control.LoggedOut:
		q.Exact = ""
		q.Title = name + " isn’t logged in"
		q.Texts = []string{plain(t.HowToLogIn) + ". Outpost uses that login, and keeps none.", "Then test it again."}
		q.Answers = []window.Choice{cancel, {Value: again, Label: "Test again", Main: true}}
		if t.New && s.Sandbox == protocol.SandboxOn && known.NeedsFolder(t.Kind) {
			q.Texts = append(q.Texts, "If it is logged in, name the folder with its login. In the sandbox, it can’t open that otherwise.")
			q.Answers = slices.Insert(q.Answers, 1, change)
		}
	case control.Unfit:
		q.Title, q.Said = name+" can’t be used with this command", t.Said
		switch q.Wrong = "It doesn’t speak ACP with this command."; {
		case t.Terminal:
			q.Wrong = "It wants a terminal, and Outpost has none for it."
		case t.Kind.Way == settings.WayReplies:
			q.Wrong = "It gets a message with this command, and doesn’t print the answer."
		case t.Replies:
			q.Wrong = "It doesn’t speak ACP with this command, and doesn’t print an answer to a message."
		}
		q.Texts = []string{"Look in its documentation for a command with ACP, or for one that takes a message and prints the answer. With that one it can only reply in the chat."}
		q.Answers = []window.Choice{cancel}
	case control.Broken:
		q.Title, q.Said = name+" couldn’t be tested", t.Said
		q.Answers = []window.Choice{cancel, {Value: again, Label: "Test again", Main: true}}
	case control.Works:
		q.Title, q.Note = name+" works", boxed(s)
		if len(q.Checks) == 0 {
			q.Facts = factsOf(t.Kind)
		}
		if t.Kind.Can.Tools == protocol.Doesnt {
			q.Title = name + " is limited to chat replies"
		}
		if t.Cant != "" {
			q.Wrong = "With your permissions it can’t start. " + cantKeep(t.Cant, s)
		}
		q.Answers = []window.Choice{{Value: endIt, Label: "Close", Main: true}}
		if t.Off {
			if q.Title += ". Turn it on?"; t.Kind.Can.Tools != protocol.Doesnt {
				q.Title = name + " works. Turn it on?"
			}
			no := "Don’t add it"
			if !t.New {
				no = "Leave it off"
			}
			q.Answers = []window.Choice{{Value: endIt, Label: no, Link: true}, {Value: keepIt, Label: "Turn it on", Main: true}}
		}
	}
	if t.Step == control.Works && slices.ContainsFunc(q.Checks, func(c window.Check) bool {
		return c.State == "asked" || c.State == "blocked" || c.State == "failed" || c.State == "unknown"
	}) {
		q.Answers = slices.Insert(q.Answers, 1, window.Choice{Value: again, Label: "Test again"})
	}
	if t.New && (t.Step == control.Unfit || t.Step == control.Broken) {
		change.Main = t.Step == control.Unfit
		q.Answers = slices.Insert(q.Answers, 1, change)
	}
	return q
}

// factsOf is what a test found, in words.
func factsOf(k settings.Kind) []window.Fact {
	is := func(could protocol.Could, not string) string {
		return map[protocol.Could]string{protocol.Does: "Yes", protocol.Doesnt: not, protocol.Untried: "Not known"}[cmp.Or(could, protocol.Untried)]
	}
	reset := is(k.Can.Limit, "No")
	return []window.Fact{
		{What: "Works with CloudReady", Is: is(k.Can.Tools, "No, it only replies")},
		{What: "Supports approval requests", Is: is(k.Can.Asks, "No")},
		{What: "Continues after a restart", Is: is(k.Can.Resume, "No, it starts anew")},
		{What: "Accepts message steering", Is: is(k.Can.Steer, "Not at once")},
		{What: "Says when its usage limit resets", Is: reset},
	}
}

// boxed is what holds an added agent on this computer.
func boxed(s control.State) string {
	const open = ", so it can open whatever you can. Where your permissions say Ask or Never, they only hold as far as it asks."
	switch s.Sandbox {
	case protocol.SandboxOn:
		return "It runs in the sandbox, with your permissions for agents and the login that you have on this computer. Programs that it starts by itself, without a shell, stay in the sandbox but aren’t asked about."
	case protocol.SandboxOff:
		return "The sandbox is off on this computer" + open
	}
	return "This Windows has no sandbox" + open
}

// ofTest does what was answered to the test that is there now.
func (h Hands) ofTest(now control.State, a Action) error {
	t := now.Trial
	if t == nil || TestOf(*t, now).ID != a.ID {
		return errGone
	}
	switch a.Value {
	case Yes, No:
		return h.Control.AnswerTrial(t.ID, t.Website, a.Value == Yes)
	case keepIt:
		return h.Control.KeepTrial(t.ID)
	case again:
		if t.New {
			return h.Control.Try(t.Kind, false, h.Where)
		}
		return h.Control.TryAgain(t.Kind.ID, false, h.Where)
	case endIt, window.ChangeIt:
		return h.Control.EndTrial(t.ID)
	}
	return fmt.Errorf("%q isn't an answer", a.Value)
}

// turnsOn tests an agent, or turns it on at once when Outpost has code for it.
func (h Hands) turnsOn(now control.State, id string) error {
	if k := settings.KindOf(now.Have, id); k != nil && k.Way == settings.WayOwn {
		return h.Control.ChangeKind(id, settings.TurnOn, h.Where)
	}
	return h.Control.TryAgain(id, false, h.Where)
}
