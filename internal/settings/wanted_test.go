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
		{Wanted{OtherBrowser, " Firefox\n"}, func(s *Settings) { s.Browser.Other = "Firefox" }},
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
