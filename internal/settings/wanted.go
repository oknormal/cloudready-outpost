package settings

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/oknormal/cloudready-outpost/internal/protocol"
)

// Wanted is one change of the settings: the name that its command has, without --, and the value. It is the only way in which the window, a command and an
// agent change one, so each of them gets the same checks. What was chosen for one person is changed with SetFor.
type Wanted struct {
	Setting string `json:"setting"`
	Value   string `json:"value"`
}

// What can be changed next to the Choices. A website is its name, as AddWebsite takes it.
const (
	TheSandbox     = "sandbox"
	TheUpdates     = "updates"
	TheLimit       = "agent-limit"
	OtherBrowser   = "other-browser"
	AddsWebsite    = "websites-add"
	RemovesWebsite = "websites-remove"
)

// What an agent sees too, and what only the person changes, with a command of its own.
const (
	TheAgents  = "agents"
	TheLogins  = "logins"
	TheFolder  = "folder"
	chatLogins = "chat-logins"
)

// String is the change as the log has it. The text about the other browser is only for agents.
func (w Wanted) String() string {
	if w.Setting == OtherBrowser {
		return "--" + w.Setting
	}
	return "--" + w.Setting + " " + w.Value
}

// Make makes all of them, or none, and says what is wrong. sandbox gives what counts on this system for these settings.
func (s *Settings) Make(all []Wanted, sandbox func(Settings) protocol.Sandbox) error {
	after := *s
	after.Websites = slices.Clone(s.Websites) // a list that is changed in place would be changed for s too
	for _, one := range all {
		if err := one.make(&after); err != nil {
			return err
		}
	}
	if err := after.BrowserFits(*s, sandbox(after)); err != nil {
		return err
	}
	*s = after
	return nil
}

// Theirs says why only the person makes such a change, whatever the value, or nothing. An agent reads it.
func (w Wanted) Theirs() error {
	why := ""
	switch {
	case w.Setting == TheSandbox:
		why = "Only the person turns the sandbox on or off."
	case strings.HasPrefix(w.Setting, "others-"):
		why = "Only the person decides about agents of others."
	case w.Setting == chatLogins || w.Setting == TheLogins:
		why = "Only the person opens and closes logins."
	case w.Setting == OtherBrowser || w.Setting == PreferredBrowser && w.Value == string(Other):
		why = "Only the person tells agents how to use another browser."
	case w.Setting == TheAgents:
		why = "Only the person adds an agent, chooses the default one, or turns one on or off."
	case w.Setting == TheFolder:
		why = "Only the person chooses the folder of a product."
	default:
		return nil
	}
	return w.theirs(why)
}

func (w Wanted) theirs(why string) error {
	if w.Setting == TheLogins || w.Setting == AddsWebsite {
		return fmt.Errorf("%s The person can do it with %q", why, w.Command())
	}
	return fmt.Errorf("%s The person can do it in the window of Outpost, or with %q", why, w.Command())
}

// Command is what the person can run for this setting.
func (w Wanted) Command() string {
	switch w.Setting {
	case TheLimit:
		return "outpost limit"
	case TheUpdates:
		return "outpost update --by-itself"
	case AddsWebsite:
		return "outpost websites --add"
	case RemovesWebsite:
		return "outpost websites --remove"
	case TheAgents, TheLogins, TheFolder:
		return "outpost " + w.Setting
	}
	return "outpost permissions --" + w.Setting
}

// Held says why an agent can't propose this as the settings are, or nothing: it would change nothing now, or open more than the question could say. sandbox
// is what counts on this system for them.
func (w Wanted) Held(s Settings, sandbox protocol.Sandbox) error {
	allow := w.Value == string(protocol.Allow)
	inSandbox := w.Setting == AddsWebsite || w.Setting == RemovesWebsite || slices.ContainsFunc(Choices, func(c Choice) bool { return c.Flag == w.Setting && c.InSandbox() })
	switch {
	case inSandbox && sandbox == protocol.SandboxNone:
		return errors.New("it doesn't count on this system, because there is no sandbox")
	case inSandbox && sandbox == protocol.SandboxOff:
		return errors.New("it doesn't count while the sandbox is off")
	case (w.Setting == AddsWebsite || w.Setting == RemovesWebsite) && s.Permissions.Internet != protocol.Listed:
		return fmt.Errorf("the list of websites doesn't count while internet is %s", s.Permissions.Internet)
	case w.Setting == AddsWebsite && strings.Contains(w.Value, "*"):
		return w.theirs("Propose websites one by one. Only the person opens all below a name.")
	case w.Setting == "deploy" && allow && len(s.Logins) > 0: // without a question, every command gets the login
		return w.theirs("A login for deploying is open to agents here, and every command could use it then.")
	case w.Setting == "browser-internet" && allow && s.Permissions.Internet != protocol.Allow: // a page would send what the agent can't
		return w.theirs(fmt.Sprintf("Agents could then reach every website with a page, although internet is %s.", s.Permissions.Internet))
	case w.Setting == PreferredBrowser && s.Browser.Use != protocol.Allow:
		return fmt.Errorf("it doesn't count while %s is %s", AgentBrowser, s.Browser.Use)
	case w.Setting == AgentBrowser && allow && s.Browser.Preferred == Other && sandbox == protocol.SandboxOn:
		return errors.New("agents would have no browser all the same: the one that the person chose only works with the sandbox off")
	}
	return nil
}

// choice is the permission that it changes, or nil.
func (w Wanted) choice() *Choice {
	for i := range Choices {
		if Choices[i].Flag == w.Setting {
			return &Choices[i]
		}
	}
	return nil
}

// Now is the value that it has. That of a website is On or Off, which says whether it is on the list.
func (w Wanted) Now(s Settings) string {
	if c := w.choice(); c != nil {
		return string(c.Get(s))
	}
	switch w.Setting {
	case TheSandbox:
		return string(s.Sandbox)
	case TheUpdates:
		return cmp.Or(s.Updates, Off)
	case TheLimit:
		return strconv.Itoa(s.AgentLimit)
	case OtherBrowser:
		return s.Browser.Other
	case AddsWebsite, RemovesWebsite:
		if slices.Contains(s.Websites, w.Value) {
			return On
		}
		return Off
	}
	return ""
}

// Is says that it has this value already.
func (w Wanted) Is(s Settings) bool {
	switch now := w.Now(s); w.Setting {
	case AddsWebsite:
		return now == On
	case RemovesWebsite:
		return now == Off
	case TheLimit:
		limit, err := strconv.Atoi(w.Value)
		return err == nil && limit == s.AgentLimit
	default:
		return now == w.Value
	}
}

// Line is the change as people read it, such as "Deploy or publish: Ask → Allow".
func (w Wanted) Line(s Settings) string {
	word := func(value string) string { return map[string]string{On: "On", Off: "Off"}[value] }
	label, now, then := w.Setting, w.Now(s), w.Value
	if c := w.choice(); c != nil {
		with := c.With(s.Sandbox)
		label, now, then = with.Menu, c.Word(protocol.Permission(now)), c.Word(protocol.Permission(then))
	}
	switch w.Setting {
	case AddsWebsite:
		return "Websites that agents may reach: add " + w.Value
	case RemovesWebsite:
		return "Websites that agents may reach: take off " + w.Value
	case TheUpdates:
		label, now, then = "Update by itself", word(now), word(then)
	case TheLimit:
		label = "Agents at a time"
	}
	return fmt.Sprintf("%s: %s → %s", label, now, then)
}

// Keeps says that an agent keeps what it started with. All else counts at once.
func (w Wanted) Keeps() bool { return w.choice() != nil && w.Setting != "new-chat" }

// More says that agents can do more after it.
func (w Wanted) More(s Settings) bool {
	switch w.Setting {
	case AddsWebsite:
		return !w.Is(s)
	case TheSandbox:
		return w.Value == string(protocol.SandboxOff) && s.Sandbox != protocol.SandboxOff
	case PreferredBrowser:
		return w.Value != string(Headless) && !w.Is(s)
	}
	c := w.choice()
	if c == nil {
		return false
	}
	ranks := map[protocol.Permission]int{protocol.Never: 1, protocol.Ask: 2, protocol.Listed: 2, OwnPorts: 2, protocol.Permission(protocol.AskRunner): 2, protocol.Permission(protocol.AskThem): 3,
		protocol.Allow: 4, AllPorts: 4}
	now, then := ranks[c.Get(s)], ranks[protocol.Permission(w.Value)]
	return now == 0 || then == 0 || then > now // one that isn't known counts as more
}

// Cards is what it means that agents can use the graphics card.
const Cards = "What uses the graphics card can reach its driver, a large part of the system that the sandbox doesn’t protect"

// Means is what the line doesn't say and the person has to know before they agree, or nothing.
func (w Wanted) Means(s Settings) string {
	switch {
	case w.Is(s):
		return ""
	case w.Setting == AddsWebsite:
		return "Agents can read from it, and send to it what they can open."
	case w.Setting == PreferredBrowser && w.Value == string(Debugger):
		return "Agents can use the sites where you sign in there."
	case w.Setting == GraphicsCard && w.Value == string(protocol.Allow):
		return Cards + "."
	case w.Setting == TheLimit:
		if limit, _ := strconv.Atoi(w.Value); limit > s.AgentLimit {
			return "More agents take more memory."
		}
	case w.Setting == TheUpdates && w.Value == Off:
		return "Outpost then stays on this version, also when a newer one closes a hole."
	}
	return ""
}

func (w Wanted) make(s *Settings) (err error) {
	switch w.Setting {
	case TheSandbox:
		return s.SetSandbox(w.Value)
	case TheUpdates:
		return s.SetUpdates(w.Value)
	case TheLimit:
		limit, err := strconv.Atoi(w.Value)
		if err != nil {
			return fmt.Errorf("%q isn't a number. The agent limit can be from 1 to %d", w.Value, protocol.MaxAgentLimit)
		}
		return s.SetAgentLimit(limit)
	case OtherBrowser:
		return s.SetOtherBrowser(w.Value)
	case AddsWebsite:
		_, err = s.AddWebsite(w.Value)
		return err
	case RemovesWebsite:
		_, err = s.RemoveWebsite(w.Value)
		return err
	}
	for _, c := range Choices {
		if c.Flag == w.Setting {
			return c.Set(s, w.Value)
		}
	}
	return fmt.Errorf("there is no setting %q", w.Setting)
}
