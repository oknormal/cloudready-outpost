// Package example has a State for everything that the window can look like. The names are made up. They are for the tests and for trying the window.
package example

import (
	"strings"

	"github.com/oknormal/cloudready-outpost/internal/known"
	"github.com/oknormal/cloudready-outpost/internal/settings"
	"github.com/oknormal/cloudready-outpost/internal/window"
)

// Example is one of them.
type Example struct {
	Name  string
	Open  window.Open
	State window.State
}

// All gives them in the order of the product specs: "window", "connect" and "folders".
func All() []Example {
	return []Example{
		{"well", window.Open{}, Well()},
		{"needs-you", window.Open{}, NeedsYou()},
		{"joining", window.Open{}, with(Well(), func(s *window.State) {
			s.Status = window.Status{Text: "1 needs you", Tone: window.Bad}
			s.Joining = []window.Joining{{ID: "product_4", Title: "Connect this computer to Garden shop?"}}
		})},
		{"no-agents", window.Open{}, with(Well(), func(s *window.State) {
			s.Line, s.Products, s.Terminals = "No agents", nil, nil
		})},
		{"not-connected", window.Open{}, NotConnected()},
		{"logged-out", window.Open{}, LoggedOut()},
		{"broken", window.Open{}, with(Well(), func(s *window.State) {
			s.Status = window.Status{Text: "No agent can start", Tone: window.Bad}
			s.Trouble = &window.Trouble{Title: "The settings can’t be read", Text: "No new agent starts until that is fixed. “outpost status” in a terminal says what is wrong."}
			s.Settings.Locked = true
		})},
		{"ending", window.Open{}, with(Well(), func(s *window.State) { s.Status, s.Ending = window.Status{Text: "Stopping …"}, true })},
		{"settings", window.Open{Settings: true}, Well()},
		{"out-of-date", window.Open{Settings: true}, with(Well(), func(s *window.State) {
			s.Settings.Update.Text, s.Settings.Update.Late, s.Settings.Update.Offered = "Out of date for 4 days. Version 0.7.0 is installed when no agent works", true, true
		})},
		{"checking", window.Open{Settings: true}, with(Well(), func(s *window.State) {
			s.Settings.Update.Text, s.Settings.Update.Checking = "Looking for a newer version …", true
		})},
		{"no-newer", window.Open{Settings: true}, with(Well(), func(s *window.State) { s.Settings.Update.Text = "There is no newer version" })},
		{"not-checked", window.Open{Settings: true}, with(Well(), func(s *window.State) {
			s.Settings.Update.Text = "Outpost couldn’t ask github.com for a newer version. Try again later"
		})},
		{"new-today", window.Open{Settings: true}, with(Well(), func(s *window.State) {
			s.Settings.Update.Text, s.Settings.Update.Late, s.Settings.Update.Offered = "Out of date. Version 0.7.0 is there. It is new, so it isn’t installed by itself yet", true, true
		})},
		{"updating", window.Open{Settings: true}, with(Well(), func(s *window.State) {
			s.Settings.Update.Text, s.Settings.Update.Checks = "Version 0.7.0 is fetched and checked, and then it runs", false
		})},
		{"no-updates", window.Open{Settings: true}, with(Well(), func(s *window.State) {
			s.Settings.Update = &window.Update{Version: "0.6.0-dev", Text: "This Outpost was built from its source, so it doesn’t update itself."}
		})},
		{"limit", window.Open{Limit: true}, Well()},
		{"memory-custom", window.Open{Limit: true}, with(Well(), func(s *window.State) {
			s.Settings.Memory = &window.Memory{Value: "own", GB: 24, Most: 32, Text: "All agents and what they run can use 24 GB of 32 GB, and each of them 12 GB",
				Note: "This system can’t hold agents to it. Outpost looks every second, and ends the largest command of an agent that is over. What grows faster than that can still fill the memory."}
		})},
		{"more-memory", window.Open{}, with(Well(), func(s *window.State) {
			s.Status = window.Status{Text: "1 needs you", Tone: window.Bad}
			s.Asks = []window.Question{{ID: "memory_1", Title: "Let an agent use up to 24 GB of memory?",
				Texts: []string{"“Checkout”: Shop, in ~/shop.", "Its limit is 16 GB now, and it uses 15.6 GB. It asks for 24 GB, until it ends.", "Free on this computer: 31 GB. All agents together can use 46 GB.", "The reason is in the words of the agent."},
				Exact: "The end-to-end tests start six browsers, and they fail with fewer.", Answers: []window.Choice{{Value: "yes", Label: "Allow", Main: true}, {Value: "no", Label: "Don’t allow"}}}}
			if len(s.Products) > 0 && len(s.Products[0].Agents) > 0 {
				s.Products[0].Agents[0].Note = "Ended “node vitest.mjs”, because its agent reached its memory limit of 16 GB"
			}
		})},
		{"earlier", window.Open{Settings: true}, with(Well(), func(s *window.State) {
			s.Settings.Groups[0].Notes = nil
			s.Settings.Restart = &window.Restart{Agents: 3, Title: "3 agents still have the earlier permissions",
				Text: "Restart them to use the new ones. They pick up where they left off. A command that runs right now is stopped.", Label: "Restart 3 agents"}
		})},
		{"restarting", window.Open{}, with(Well(), func(s *window.State) {
			s.Status = window.Status{Text: "1 needs you", Tone: window.Bad}
			for _, p := range s.Products {
				for i := range p.Agents {
					p.Agents[i].Doing = window.Status{Text: "Restarting"}
				}
			}
			s.Needs = []window.Agent{{ID: "start_4", Name: "Prices", Chat: true, Lost: true,
				Doing: window.Status{Text: "Didn’t come back after the restart: Claude Code isn’t logged in", Tone: window.Bad}}}
		})},
		{"agents", window.Open{Page: "agents"}, Well()},
		{"agents-only-here", window.Open{Page: "agents"}, with(Well(), func(s *window.State) {
			a := &s.Settings.Agents
			a.On, a.Off, a.Adds = a.On[:1], nil, false
			a.Note = "Other agents can’t run here while the sandbox is on. On a Mac it only holds the commands of an agent, not the agent itself. The sandbox is one setting for all agents, under Permissions."
		})},
		{"testing", window.Open{Page: "agents"}, tests(window.Question{ID: "trial_1 testing", Title: "Testing Quill …",
			Texts:   []string{"Testing in a temporary folder. Your project files stay untouched."},
			Checks:  []window.Check{{ID: "start", Label: "Start the agent", State: "passed"}, {ID: "tools", Label: "Use CloudReady tools", State: "passed"}, {ID: "command", Label: "Command access", State: "passed"}, {ID: "edit", Label: "File editing", State: "active"}, {ID: "limit", Label: "Report usage limit resets", State: "pending"}, {ID: "steer", Label: "Accepts message steering", State: "pending"}, {ID: "resume", Label: "Continue after a restart", State: "pending"}},
			Answers: []window.Choice{{Value: "end", Label: "Stop the test", Link: true}}})},
		{"tested", window.Open{Page: "agents"}, tests(window.Question{ID: "trial_1 works", Title: "Quill works. Turn it on?", Facts: []window.Fact{{What: "Works with CloudReady", Is: "Yes"},
			{What: "Supports approval requests", Is: "Yes"}, {What: "Continues after a restart", Is: "No, it starts anew"}, {What: "Accepts message steering", Is: "Not at once"},
			{What: "Says when its usage limit resets", Is: "Not known"}},
			Note:    "It runs in the sandbox, with your permissions for agents and the login that you have on this computer. Programs that it starts by itself, without a shell, stay in the sandbox but aren’t asked about.",
			Answers: []window.Choice{{Value: "end", Label: "Don’t add it", Link: true}, {Value: "keep", Label: "Turn it on", Main: true}}})},
		{"wants-login", window.Open{Page: "agents"}, tests(window.Question{ID: "trial_1 logged-out", Title: "Quill isn’t logged in",
			Texts:   []string{"Log in to it in a terminal, as you do when you use it yourself. Outpost uses that login, and keeps none.", "Then test it again."},
			Answers: []window.Choice{{Value: "end", Label: "Cancel", Link: true}, {Value: "again", Label: "Test again", Main: true}}})},
		{"unfit", window.Open{Page: "agents"}, tests(window.Question{ID: "trial_1 unfit", Title: "Quill can’t be used with this command", Wrong: "It wants a terminal, and Outpost has none for it.",
			Texts: []string{"Look in its documentation for a command with ACP, or for one that takes a message and prints the answer. With that one it can only reply in the chat."}, Said: "error: stdin is not a terminal",
			Answers: []window.Choice{{Value: "end", Label: "Cancel", Link: true}, {Value: window.ChangeIt, Label: "Change the command", Main: true}}})},
		{"wants-website", window.Open{Page: "agents"}, tests(window.Question{ID: "trial_1 asking api.quill.example", Title: "Quill needs api.quill.example. Allow it for Quill?",
			Answers: []window.Choice{{Value: "no", Label: "Don’t allow"}, {Value: "yes", Label: "Allow", Main: true}}})},
		{"browser-other", window.Open{Settings: true}, with(Well(), func(s *window.State) {
			b := &s.Settings.Browser
			b.Preferred.Value, b.About[2].Held, b.About[2].Cant = "other", "", false
			b.Other = "Firefox Developer Edition. Start it with: firefox-dev -P agents --remote-debugging-port\nConnect with WebDriver BiDi, at the address that it prints."
		})},
		{"no-browser", window.Open{Settings: true}, with(Well(), func(s *window.State) {
			b := &s.Settings.Browser
			b.Preferred.Value, b.Other = "other", "Firefox Developer Edition"
			b.About[0].Held = "There is no Chrome on this computer that Outpost can use. It needs Google Chrome, Chromium, Microsoft Edge or Brave."
			b.About[1].Held = b.About[0].Held
			b.About[2].Held += " Agents have no browser until you choose another one."
		})},
		{"connect", window.Open{}, asks(Connect())},
		{"folder", window.Open{}, asks(Folder())},
		{"folder-wrong", window.Open{}, asks(FolderWrong())},
		{"split", window.Open{}, asks(Split())},
		{"move", window.Open{}, asks(Move())},
		{"in-the-way", window.Open{}, asks(InTheWay())},
		{"settings-folder", window.Open{Settings: true}, with(Well(), func(s *window.State) { q := FolderWrong(); s.Settings.Question = &q })},
		{"settings-move", window.Open{Settings: true}, with(Well(), func(s *window.State) { q := Move(); s.Settings.Question = &q })},
		{"settings-off", window.Open{Settings: true}, with(LoggedOut(), func(s *window.State) {
			s.Settings.Folders, s.Settings.Shared, s.Settings.Moves, s.Settings.Refused = nil, "", nil, nil
		})},
		{"hostile", window.Open{}, Hostile()},
		{"settings-hostile", window.Open{Settings: true}, Hostile()},
	}
}

func with(s window.State, change func(*window.State)) window.State { change(&s); return s }

// tests is the page about agents while one is tested.
func tests(q window.Question) window.State {
	return with(Well(), func(s *window.State) {
		command := "/home/sam/.local/bin/quill serve --acp"
		if !strings.Contains(q.ID, " testing") && !strings.Contains(q.ID, " logged-out") && !strings.Contains(q.ID, " asking") {
			q.Exact = command
		}
		s.Settings.Agents.Test, s.Settings.Agents.Changes = &q, q.ID != "trial_1 testing"
		s.Settings.Agents.Form = &window.Typed{Command: command, Name: "Quill", Login: "~/.quill"}
	})
}

func asks(q window.Question) window.State {
	return with(Well(), func(s *window.State) { s.Question = &q })
}

var (
	working = window.Status{Text: "Working", Tone: window.Good}
	waits   = window.Status{Text: "Waits for you to write"}
)

func Well() window.State {
	return window.State{
		Name: "sam-desktop", Line: "3 of 6 agents, 2 working", Status: window.Status{Text: "Connected", Tone: window.Good},
		Products: []window.Product{
			{Name: "Photo prints", Agents: []window.Agent{
				{ID: "start_1", Name: "Workstream agent, Gift wrapping", Doing: working, Chat: true, Page: true},
				{ID: "start_2", Name: "Nora Lindqvist’s agent", Doing: working},
			}},
			{Name: "Orchard", Agents: []window.Agent{{ID: "start_3", Name: "Console agent, Orchard", Doing: waits, Chat: true}}},
		},
		Terminals: []window.Terminal{{ID: "terminal_1", Folder: "~/dev/orchard"}, {ID: "terminal_2", Folder: "~/dev/prints-api", Asked: true}},
		Settings:  Settings(),
	}
}

func NeedsYou() window.State {
	s := Well()
	s.Line, s.Status, s.Terminals = "3 of 6 agents, 1 working", window.Status{Text: "2 need you", Tone: window.Bad}, nil
	s.Asks = []window.Question{{ID: "request_1", Title: "Nora Lindqvist’s agent wants to push to main", Exact: "git push origin main",
		Note:    "Photo prints, in ~/products/photo-prints",
		Answers: []window.Choice{{Value: "yes", Label: "Allow once", Main: true}, {Value: "no", Label: "Don’t allow"}}}}
	s.Needs = []window.Agent{{ID: "start_1", Name: "Workstream agent, Gift wrapping", Doing: window.Status{Text: "Asks you something in its chat", Tone: window.Bad}, Chat: true}}
	s.Products = []window.Product{{Name: "Orchard", Agents: []window.Agent{{ID: "start_3", Name: "Console agent, Orchard", Doing: working, Chat: true}}}}
	s.Asks[0].Answers = append(s.Asks[0].Answers, window.Choice{Value: "stop", Label: "Stop this agent", Link: true})
	return s
}

func NotConnected() window.State {
	s := Well()
	s.Line, s.Status = "", window.Status{Text: "Not connected", Tone: window.Held}
	s.Trouble = &window.Trouble{Title: "CloudReady can’t be reached", Text: "Outpost tries again by itself. No new agent can start until then.",
		Button: &window.Button{Do: window.TryAgain, Label: "Try again now"}}
	return s
}

func LoggedOut() window.State {
	s := Well()
	s.Line, s.Status, s.Products, s.Terminals = "", window.Status{Text: "Not connected", Tone: window.Held}, nil, nil
	s.Trouble = &window.Trouble{Title: "Logged out", Text: "This computer isn’t connected to an account any more. Log in to run agents here.",
		Button: &window.Button{Do: window.LogIn, Label: "Log in", Main: true}}
	s.Settings.Off = true
	return s
}

func Settings() window.Settings {
	all := []window.Value{{Value: "allow", Label: "Allow"}, {Value: "ask", Label: "Ask"}, {Value: "never", Label: "Never"}}
	others := []window.Value{{Value: "you", Label: "You are asked"}, {Value: "they", Label: "They are asked"}, {Value: "never", Label: "Never"}}
	return window.Settings{
		Limit: 6, MostAgents: 50,
		Memory: &window.Memory{Value: "automatic", GB: 46, Most: 64, Text: "All agents and what they run can use 46 GB of 64 GB, and each of them 16 GB"},
		Groups: []window.Group{
			{Name: "Permissions", Settings: []window.Setting{
				{ID: "new-chat", Label: "Start an agent for a new chat", Value: "allow", Values: all[:2]},
				{ID: "edit", Label: "Read and edit files in the folder", Value: "allow", Values: all},
				{ID: "commands", Label: "Run commands", Value: "allow", Values: all},
				{ID: "push-main", Label: "Push to main or master, and merge", Value: "ask", Values: all},
				{ID: "deploy", Label: "Deploy or publish", Value: "ask", Values: all},
			}, Notes: []string{"Agents that run get a change when you restart them"}},
			{Name: "Agents of others", Settings: []window.Setting{
				{ID: "others-push-main", Label: "Push to main, and merge", Value: "you", Values: others},
				{ID: "others-deploy", Label: "Deploy or publish", Value: "you", Values: others},
			}},
			{Name: "Sandbox", Settings: []window.Setting{
				{ID: "sandbox", Label: "Sandbox", Value: "on", Values: []window.Value{{Value: "on", Label: "On"}, {Value: "off", Label: "Off"}}},
				{ID: "internet", Label: "Agent’s internet", Value: "allow",
					Values: []window.Value{{Value: "allow", Label: "Allow"}, {Value: "listed", Label: "Only these websites"}, {Value: "never", Label: "Never"}}},
			}},
		},
		Agents:  Agents(),
		Browser: Browser(),
		Users: []window.Users{{Product: "Photo prints", All: []window.User{
			{ID: "person_1", Name: "Nora Lindqvist", Own: true, Is: []string{"allow", "allow", "ask", "never", "they"}},
			{ID: "person_2", Name: "Omar Haddad", Is: []string{"allow", "allow", "allow", "you", "you"}},
			{ID: "person_3", Name: "Omar Haddad", Is: []string{"allow", "allow", "allow", "you", "you"}},
		}, More: "And 2 other users. In a terminal: outpost permissions --users"}, {Product: "Orchard", All: []window.User{
			{ID: "person_1", Name: "Nora Lindqvist", Own: true, Is: []string{"allow", "allow", "ask", "never", "they"}},
		}}},
		Own: []window.Setting{
			{ID: "new-chat", Label: "Start an agent for a new chat", Values: all[:2]},
			{ID: "edit", Label: "Read and edit files in the folder", Values: all},
			{ID: "commands", Label: "Run commands", Values: all},
			{ID: "push-main", Label: "Push to main, and merge", Values: others},
			{ID: "deploy", Label: "Deploy or publish", Values: others},
		},
		Folders: Split().Folders, Shared: "2 products share one",
		Update: &window.Update{Version: "0.6.0", Text: "Up to date", Checks: true,
			Itself: &window.Setting{ID: "updates", Label: "Update by itself", Value: "on", Values: []window.Value{{Value: "on", Label: "On"}, {Value: "off", Label: "Off"}}}},
		Moves:   []window.Moved{{ID: "moved_1", Name: "Photo prints", About: "2 projects, from ~/dev to ~/products/photo-prints"}},
		Refused: []string{"registry.npmjs.org", "fonts.example.com", "xn--80ak6aa92e.com"},
	}
}

// Agents is the page about the agents of this computer.
func Agents() window.Agents {
	return window.Agents{
		On: []window.Kind{
			{ID: "claude-code", Name: "Claude Code", Doing: window.Status{Text: "Ready, default agent"}, First: true, Icon: "claude-code"},
			{ID: "opencode", Name: "OpenCode", Doing: window.Status{Text: "Not logged in", Tone: window.Bad}, Note: strings.ReplaceAll(known.HowToLogIn(settings.Kind{Command: []string{"opencode", "acp"}}), "`", "") + ".", Icon: "opencode", Command: "/home/sam/.local/bin/opencode acp", Added: true},
			{ID: "gemini", Name: "Gemini CLI", Doing: window.Status{Text: "At its usage limit until 6:00 PM", Tone: window.Held}, Icon: "gemini", Command: "/home/sam/.local/bin/gemini --acp", Added: true},
			{ID: "quill", Name: "Quill", Doing: window.Status{Text: "Ready"}, Command: "/home/sam/.local/bin/quill serve --acp", Added: true},
		},
		Off: []window.Kind{
			{ID: "aider", Name: "Aider", Command: "/home/sam/.local/bin/aider-acp", Added: true},
			{ID: "goose", Name: "Goose", Command: "/usr/local/bin/goose acp"},
			{ID: "devin", Name: "Devin", Command: "/usr/local/bin/devin acp", Needs: true, Form: &window.Typed{Command: "/usr/local/bin/devin acp", Name: "Devin"}},
		},
		Adds: true, Login: true, Changes: true,
	}
}

// Browser is the page about the browser of agents, with the sandbox on.
func Browser() window.Browser {
	return window.Browser{
		Use: window.Setting{ID: "agent-browser", Label: "Agents use a browser", Value: "allow", Values: []window.Value{{Value: "allow", Label: "Allow"}, {Value: "never", Label: "Never"}}},
		Preferred: window.Setting{ID: "preferred-browser", Label: "Preferred browser", Value: "headless",
			Values: []window.Value{{Value: "headless", Label: "Chrome Headless"}, {Value: "debugger", Label: "Chrome Debugger"}, {Value: "other", Label: "Other"}}},
		About: []window.About{
			{Value: "headless", Text: "Outpost starts it without a window. It isn’t signed in to your sites."},
			{Value: "debugger", Text: "Outpost starts it in a window of its own. You can watch it, and sign in there yourself."},
			{Value: "other", Text: "You write how agents start it and connect to it.", Held: "Only works with the sandbox off. It is on now.", Cant: true},
		},
	}
}

func Connect() window.Question {
	return window.Question{ID: "connection_1", Title: "Connect this computer to Photo prints?",
		Texts: []string{"Agents of the product Photo prints can then run here.",
			"4 people can use it, and whoever joins the product later. Their agents use your logins for the agents you enable and Git."},
		Answers: []window.Choice{{Value: "no", Label: "Don’t connect"}, {Value: "me", Label: "Only for me"}, {Value: "yes", Label: "Connect", Main: true}}}
}

func Folder() window.Question {
	return window.Question{ID: "folder_1", Title: "Where are the projects of Photo prints?",
		Texts:   []string{"Its agents see only this folder. No other product can be in it."},
		Pick:    &window.Pick{Path: "~/products/photo-prints", About: "New and empty. An agent can clone the repository into it"},
		Answers: []window.Choice{{Value: "use", Label: "Use this folder", Main: true}}}
}

func FolderWrong() window.Question {
	q := Folder()
	q.Pick.Wrong = "~/dev can’t be the folder of Photo prints: Orchard is in it, in ~/dev/orchard. Choose one that is only for Photo prints."
	return q
}

func Split() window.Question {
	return window.Question{ID: "split_1", Title: "3 products are in ~/dev",
		Texts: []string{"Your agents can use the shared folder. Assign a dedicated folder to isolate a product’s agents and share this Outpost with your team."},
		Folders: []window.Folder{
			{ID: "product_1", Name: "Photo prints", About: "Worked in photo-prints and prints-api"},
			{ID: "product_2", Name: "Orchard", About: "Worked in orchard"},
			{ID: "product_3", Name: "Garden shop", About: "~/products/garden-shop", Own: true},
		},
		Answers: []window.Choice{{Value: "later", Label: "Later", Link: true}}}
}

func Move() window.Question {
	return window.Question{ID: "move_1", Title: "Move the projects of Photo prints?",
		Texts: []string{"From ~/dev to ~/products/photo-prints. Nothing moves before you press Move."},
		Items: []window.Item{{ID: "photo-prints", Name: "photo-prints", About: "with 12 worktrees", Chosen: true},
			{ID: "prints-api", Name: "prints-api", About: "with 3 worktrees", Chosen: true}, {ID: "notes", Name: "notes", About: "Not sure whose this is"}},
		Note:    "Terminals, editors and scripts that have the old paths need the new ones. You can undo it later in Outpost.",
		Answers: []window.Choice{{Value: "empty", Label: "Start empty"}, {Value: "move", Label: "Move", Main: true, Counts: true}}}
}

func InTheWay() window.Question {
	return window.Question{ID: "move_1", Title: "Nothing was moved",
		Texts:   []string{"An agent works in photo-prints now, and a program has a file open in prints-api. Try again when both are done."},
		Answers: []window.Choice{{Value: "close", Label: "Close"}, {Value: "again", Label: "Try again", Main: true}}}
}

// Hostile has names and a command that try to be more than text, and that are very long.
func Hostile() window.State {
	const mark = `<img src=x onerror="outpost.say({act:{do:'quit'}})"><script>alert(1)</script></script>`
	s := NeedsYou()
	s.Name = mark
	s.Asks[0].Title = "Nora <b>Lindqvist</b>’s agent wants to push to main"
	s.Asks[0].Exact = "git push origin main\u202e # \u2066niam\u00a0\u200b\n\trm -rf ~ " + mark
	s.Needs[0].Name = "Workstream agent, " + mark + " with_a_very_long_name_that_has_no_place_to_break_it_anywhere_and_goes_on"
	s.Products[0].Name = mark
	s.Products[0].Agents[0].Name = "\u202etxet desrever, " + mark
	s.Settings.Users[0].Product, s.Settings.Users[0].All[0].Name = mark, mark+" "+strings.Repeat("a_very_long_name", 9)
	s.Settings.Agents.On[0].Name, s.Settings.Agents.On[0].Doing.Text = mark, mark
	s.Settings.Agents.Off[0].Name, s.Settings.Agents.Wrong = "\u202e"+strings.Repeat("a_very_long_name", 9), mark
	s.Settings.Refused = []string{mark, "a.very.long.name.of.a.website.that.goes.on.and.on.and.does.not.fit.in.one.line.example.com"}
	return s
}
