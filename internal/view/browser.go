package view

import (
	"github.com/oknormal/cloudready-outpost/internal/control"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

// theOther is the ID of a Set with the text about the other browser, which chooses that too.
const theOther = "other-browser"

// Browser is the browser that agents use themselves.
type Browser struct {
	// Use is whether they may, and Preferred which one.
	Use, Preferred Setting
	// About has what there is to say about each value of Preferred.
	About []About
	// Other is what the person wrote about their own.
	Other string
	// Closed says that no agent has a browser although the person allowed it, because the sandbox was turned on after Other was chosen.
	Closed bool
}

// About is one of the browsers.
type About struct {
	Value, Text string
	// Held is why it doesn't work now, or nothing. Cant says that it can't be chosen because of that.
	Held string
	Cant bool
}

// BrowserClosed says that nobody has a browser, and what to do about it.
const BrowserClosed = "Agents have no browser until you choose another one."

func browserOf(s control.State) (v Browser) {
	for _, c := range settings.Choices {
		one, now := settingOf(c), protocol.Permission("")
		if c.OfBrowser() {
			now = c.Get(s.Settings)
			one.Value, one.Word = string(now), c.Word(now)
		}
		switch c.Flag {
		case settings.AgentBrowser:
			v.Use = one
		case settings.PreferredBrowser:
			v.Preferred = one
		}
	}
	v.Other = s.Settings.Browser.Other
	v.Closed = s.Settings.Browser.Closed(s.Sandbox)
	own := About{Value: string(settings.Other), Text: "You write how agents start it and connect to it."}
	if s.Sandbox == protocol.SandboxOn {
		own.Held, own.Cant = "Only works with the sandbox off. It is on now.", true
		if v.Closed {
			own.Held += " " + BrowserClosed
		}
	}
	v.About = []About{
		{Value: string(settings.Headless), Text: "Outpost starts it without a window. It isn’t signed in to your sites.", Held: s.NoBrowser[settings.Headless]},
		{Value: string(settings.Debugger), Text: "Outpost starts it in a window of its own. You can watch it, and sign in there yourself.", Held: s.NoBrowser[settings.Debugger]},
		own,
	}
	return v
}

// change makes a change of the browser, and refuses one that doesn't work with this sandbox.
func changeBrowser(s *settings.Settings, sandbox protocol.Sandbox, id, value string) error {
	before := *s
	if id == theOther {
		if err := s.SetOtherBrowser(value); err != nil {
			return err
		}
		s.Browser.Preferred = settings.Other
	} else if err := change(s, id, value); err != nil {
		return err
	}
	return s.BrowserFits(before, sandbox)
}
