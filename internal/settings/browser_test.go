package settings

import (
	"os"
	"strings"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/protocol"
)

func choose(t *testing.T, s *Settings, flag, value string) {
	t.Helper()
	for _, c := range Choices {
		if c.Flag == flag {
			if err := c.Set(s, value); err != nil {
				t.Fatal(err)
			}
			return
		}
	}
	t.Fatal("there is no", flag)
}

// After an update nobody has a browser, and nothing about it is in the file before the person chose something: an earlier version can still read that.
func TestNoBrowserAtFirst(t *testing.T) {
	s := store(t)
	written(t, s, `{"version": 4, "account": "sam@example.com"}`)
	now, err := s.Load()
	if err != nil || now.Browser != (Browser{Use: protocol.Never, Preferred: Headless}) {
		t.Fatalf("%+v %v", now.Browser, err)
	}
	if _, err := s.Change(func(s *Settings) error { s.AgentLimit = 3; return nil }); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(s.File()); strings.Contains(string(data), `"browser"`) {
		t.Errorf("%s", data)
	}
	if _, err := s.Change(func(s *Settings) error {
		choose(t, s, AgentBrowser, "allow")
		choose(t, s, PreferredBrowser, "debugger")
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if now, err := s.Load(); err != nil || now.Browser != (Browser{Use: protocol.Allow, Preferred: Debugger}) {
		t.Fatalf("%+v %v", now.Browser, err)
	}
}

func TestTheOtherBrowserNeedsItsText(t *testing.T) {
	s := store(t)
	if _, err := s.Change(func(s *Settings) error { choose(t, s, PreferredBrowser, "other"); return nil }); err == nil {
		t.Error("there is no text, and it was taken")
	}
	now, err := s.Change(func(s *Settings) error {
		choose(t, s, PreferredBrowser, "other")
		return s.SetOtherBrowser("\r\n\r\nFirefox. Start it with: firefox -P agents\r\nThe port is 9222\r\n")
	})
	if err != nil || now.Browser.Other != "Firefox. Start it with: firefox -P agents\nThe port is 9222" {
		t.Fatalf("%q %v", now.Browser.Other, err)
	}
	if _, err := s.Change(func(s *Settings) error { return s.SetOtherBrowser("  \n") }); err == nil {
		t.Error("the text of the one that is chosen was taken away")
	}
}

func TestNoSecretsAboutTheBrowser(t *testing.T) {
	for text, want := range map[string]bool{
		"Start it with: chromium --remote-debugging-port=9222": true, "The exit code is 3 when it is there already": true, "Your token is in ~/.shop/token1, which you can't read": true,
		"It asks for a password. Leave that to me": true, strings.Repeat("a", protocol.MaxPrompt): true,
		"The password is hunter22": false, "password: hunter22": false, "PIN = 4711": false, "ghp_abcdefghijklmnop1234": false, "Open https://sam:hunter2@example.com/": false,
		"-----BEGIN OPENSSH PRIVATE KEY-----": false, "api key: a1b2c3d4": false, strings.Repeat("a", protocol.MaxPrompt+1): false, "a\x00b": false,
	} {
		if err := new(Settings).SetOtherBrowser(text); (err == nil) != want {
			t.Errorf("%.60q: %v", text, err)
		}
	}
}

// Other can't be chosen while the sandbox is on. When that is turned on later, the choice stays, and no agent has a browser until the person chooses another.
func TestTheOtherBrowserAndTheSandbox(t *testing.T) {
	before := Defaults()
	before.Browser = Browser{Use: protocol.Allow, Preferred: Headless, Other: "Firefox"}
	other := before
	other.Browser.Preferred = Other
	if other.BrowserFits(before, protocol.SandboxOn) == nil {
		t.Error("it was chosen with the sandbox on")
	}
	for _, sandbox := range []protocol.Sandbox{protocol.SandboxOff, protocol.SandboxNone} {
		if err := other.BrowserFits(before, sandbox); err != nil || other.Browser.Closed(sandbox) {
			t.Errorf("%s: %v", sandbox, err)
		}
	}
	if err := other.BrowserFits(other, protocol.SandboxOn); err != nil || !other.Browser.Closed(protocol.SandboxOn) {
		t.Errorf("the sandbox was turned on later: %v", err)
	}
	if other.Browser.Use = protocol.Never; other.Browser.Closed(protocol.SandboxOn) {
		t.Error("nobody wants a browser")
	}
}
