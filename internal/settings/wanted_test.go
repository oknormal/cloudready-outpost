package settings

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/protocol"
)

func chosen(s Settings) protocol.Sandbox { return s.Sandbox }

func TestMakeIsWhatEachSettingDoes(t *testing.T) {
	for _, c := range Choices {
		for _, value := range append(slices.Clone(c.Values), "always", "") {
			want, is := Defaults(), Defaults()
			want.Browser.Other, is.Browser.Other = "Firefox", "Firefox"
			want.Sandbox, is.Sandbox = protocol.SandboxOff, protocol.SandboxOff
			wrong := c.Set(&want, string(value))
			if err := is.Make([]Wanted{{c.Flag, string(value)}}, chosen); (err == nil) != (wrong == nil) || err != nil && err.Error() != wrong.Error() {
				t.Errorf("--%s %s: %v, and not %v", c.Flag, value, err, wrong)
			}
			if !reflect.DeepEqual(is, want) {
				t.Errorf("--%s %s: %+v", c.Flag, value, is)
			}
		}
	}
	for _, one := range []struct {
		wanted Wanted
		want   func(*Settings)
	}{
		{Wanted{TheSandbox, "off"}, func(s *Settings) { s.Sandbox = protocol.SandboxOff }},
		{Wanted{TheUpdates, "on"}, func(s *Settings) { s.Updates = On }},
		{Wanted{TheLimit, "12"}, func(s *Settings) { s.AgentLimit = 12 }},
		{Wanted{OtherBrowser, "\nFirefox\n"}, func(s *Settings) { s.Browser.Other = "Firefox" }},
		{Wanted{AddsWebsite, "https://Example.com/a"}, func(s *Settings) { s.Websites = append(s.Websites, "example.com") }},
		{Wanted{RemovesWebsite, Defaults().Websites[0]}, func(s *Settings) { s.Websites = s.Websites[1:] }},
	} {
		want, is := Defaults(), Defaults()
		one.want(&want)
		if err := is.Make([]Wanted{one.wanted}, chosen); err != nil || !reflect.DeepEqual(is, want) {
			t.Errorf("%s: %v %+v", one.wanted, err, is)
		}
	}
	for _, one := range []Wanted{{TheSandbox, "none"}, {TheUpdates, ""}, {TheLimit, "0"}, {TheLimit, "51"}, {TheLimit, "six"}, {OtherBrowser, "The password is hunter22"}, {AddsWebsite, "10.0.0.1"},
		{RemovesWebsite, "not.there.example"}, {"server", "https://evil.example"}, {"runner", "person_1"}, {"", ""}} {
		s := Defaults()
		if err := s.Make([]Wanted{one}, chosen); err == nil || !reflect.DeepEqual(s, Defaults()) {
			t.Errorf("%s was taken: %v", one, err)
		}
	}
}

func TestMakeMakesAllOrNone(t *testing.T) {
	s := Defaults()
	list := slices.Clone(s.Websites)
	if s.Make([]Wanted{{"deploy", "never"}, {RemovesWebsite, list[0]}, {AddsWebsite, "example.com"}, {"edit", "maybe"}}, chosen) == nil {
		t.Error("a wrong one was taken")
	}
	if !reflect.DeepEqual(s, Defaults()) || !slices.Equal(s.Websites, list) {
		t.Errorf("something was changed: %+v", s)
	}
	// The browser of the person needs the sandbox to be off after all of them, in whatever order they come
	other := []Wanted{{PreferredBrowser, "other"}, {OtherBrowser, "Firefox"}}
	if s.Make(other, chosen) == nil {
		t.Error("another browser was taken with the sandbox on")
	}
	if err := s.Make(append(other, Wanted{TheSandbox, "off"}), chosen); err != nil || s.Browser.Preferred != Other {
		t.Errorf("%v %+v", err, s.Browser)
	}
	// It was chosen before the sandbox was turned on again, so that isn't wrong
	if err := s.Make([]Wanted{{TheSandbox, "on"}}, chosen); err != nil {
		t.Error(err)
	}
}

func TestTheLogHasNoTextOfTheBrowser(t *testing.T) {
	if said := (Wanted{OtherBrowser, "Firefox, in profile agents"}).String(); strings.Contains(said, "Firefox") {
		t.Error(said)
	}
	if said := (Wanted{"deploy", "ask"}).String(); said != "--deploy ask" {
		t.Error(said)
	}
}

func TestWhatAnAgentCanPropose(t *testing.T) {
	theirs := []Wanted{{TheSandbox, "off"}, {TheSandbox, "on"}, {"others-push-main", "never"}, {"others-deploy", "person"}, {"chat-logins", "never"}, {TheLogins, "~/.aws"}, {OtherBrowser, "Firefox"},
		{PreferredBrowser, "other"}, {TheAgents, "codex"}, {TheFolder, "~/shop"}}
	for _, one := range theirs {
		err := one.Theirs()
		if err == nil || !strings.Contains(err.Error(), `"outpost `) {
			t.Errorf("%s: %v", one, err)
		}
		if inWindow := one.Setting != TheLogins; strings.Contains(err.Error(), "in the window") != inWindow {
			t.Errorf("%s: window hint %v in %v", one, inWindow, err)
		}
	}
	if err := (Wanted{AddsWebsite, "*.example.com"}).Held(func() Settings { s := Defaults(); s.Permissions.Internet = protocol.Listed; return s }(), protocol.SandboxOn); err == nil || strings.Contains(err.Error(), "in the window") {
		t.Errorf("wildcard website: %v", err)
	}
	for _, one := range []Wanted{{"deploy", "allow"}, {"internet", "allow"}, {TheLimit, "9"}, {TheUpdates, "off"}, {AddsWebsite, "example.com"}, {PreferredBrowser, "debugger"}} {
		if err := one.Theirs(); err != nil {
			t.Errorf("%s: %v", one, err)
		}
	}
	listed := func(s *Settings) { s.Permissions.Internet = protocol.Listed }
	for _, c := range []struct {
		one     Wanted
		change  func(*Settings)
		sandbox protocol.Sandbox
		held    string
	}{
		{Wanted{"deploy", "allow"}, nil, protocol.SandboxOn, ""},
		{Wanted{"deploy", "allow"}, func(s *Settings) { s.Logins = []string{"/home/ada/.aws"} }, protocol.SandboxOn, "every command could use it"},
		{Wanted{"deploy", "never"}, func(s *Settings) { s.Logins = []string{"/home/ada/.aws"} }, protocol.SandboxOn, ""},
		{Wanted{"browser-internet", "allow"}, nil, protocol.SandboxOn, ""},
		{Wanted{"browser-internet", "allow"}, listed, protocol.SandboxOn, "although internet is listed"},
		{Wanted{"browser-internet", "never"}, listed, protocol.SandboxOn, ""},
		{Wanted{"internet", "allow"}, listed, protocol.SandboxOn, ""},
		{Wanted{"internet", "never"}, nil, protocol.SandboxOff, "while the sandbox is off"},
		{Wanted{"internet", "never"}, nil, protocol.SandboxNone, "no sandbox"},
		{Wanted{"deploy", "allow"}, nil, protocol.SandboxOff, ""},
		{Wanted{AddsWebsite, "example.com"}, listed, protocol.SandboxOn, ""},
		{Wanted{AddsWebsite, "*.example.com"}, listed, protocol.SandboxOn, "one by one"},
		{Wanted{RemovesWebsite, "*.example.com"}, listed, protocol.SandboxOn, ""},
		{Wanted{AddsWebsite, "example.com"}, nil, protocol.SandboxOn, "while internet is allow"},
		{Wanted{AddsWebsite, "example.com"}, listed, protocol.SandboxOff, "while the sandbox is off"},
		{Wanted{PreferredBrowser, "debugger"}, nil, protocol.SandboxOn, "while agent-browser is never"},
		{Wanted{PreferredBrowser, "debugger"}, func(s *Settings) { s.Browser.Use = protocol.Allow }, protocol.SandboxOn, ""},
		{Wanted{AgentBrowser, "allow"}, nil, protocol.SandboxOn, ""},
		{Wanted{AgentBrowser, "allow"}, func(s *Settings) { s.Browser.Preferred = Other }, protocol.SandboxOn, "only works with the sandbox off"},
		{Wanted{AgentBrowser, "allow"}, func(s *Settings) { s.Browser.Preferred = Other }, protocol.SandboxOff, ""},
	} {
		s := Defaults()
		if c.change != nil {
			c.change(&s)
		}
		if err := c.one.Held(s, c.sandbox); (err == nil) != (c.held == "") || err != nil && !strings.Contains(err.Error(), c.held) {
			t.Errorf("%s with the sandbox %s: %v, and not %q", c.one, c.sandbox, err, c.held)
		}
	}
}

func TestHowAChangeIsSaid(t *testing.T) {
	for _, c := range []struct {
		one         Wanted
		line, means string
		more, keeps bool
	}{
		{Wanted{"deploy", "allow"}, "Deploy or publish: Ask → Allow", "", true, true},
		{Wanted{"deploy", "never"}, "Deploy or publish: Ask → Never", "", false, true},
		{Wanted{"internet", "listed"}, "Agent’s internet: Allow → Only these websites", "", false, true},
		{Wanted{AddsWebsite, "example.com"}, "Websites that agents may reach: add example.com", "send to it what they can open", true, false},
		{Wanted{AddsWebsite, "a.example"}, "Websites that agents may reach: add a.example", "", false, false}, // it is there
		{Wanted{RemovesWebsite, "a.example"}, "Websites that agents may reach: take off a.example", "", false, false},
		{Wanted{TheLimit, "9"}, "Agents at a time: 6 → 9", "take more memory", false, false},
		{Wanted{TheLimit, "2"}, "Agents at a time: 6 → 2", "", false, false},
		{Wanted{TheUpdates, "off"}, "Update by itself: On → Off", "stays on this version", false, false},
		{Wanted{PreferredBrowser, "debugger"}, "", "where you sign in", true, true},
		{Wanted{GraphicsCard, "allow"}, "", "its driver", true, true},
		{Wanted{"new-chat", "ask"}, "Start an agent for a new chat: Allow → Ask", "", false, false},
	} {
		s := Defaults()
		s.Websites, s.AgentLimit, s.Updates = []string{"a.example"}, 6, On
		line, means := c.one.Line(s), c.one.Means(s)
		if c.line != "" && line != c.line || (means == "") != (c.means == "") || !strings.Contains(means, c.means) {
			t.Errorf("%s: %q, %q", c.one, line, means)
		}
		if c.one.More(s) != c.more || c.one.Keeps() != c.keeps {
			t.Errorf("%s: more %v, keeps %v", c.one, c.one.More(s), c.one.Keeps())
		}
		if err := s.Make([]Wanted{c.one}, func(Settings) protocol.Sandbox { return protocol.SandboxOn }); c.line != "" && !c.one.Is(s) && !strings.Contains(c.line, "add a.example") {
			t.Errorf("%s: it isn't so after it: %v", c.one, err)
		}
	}
}
