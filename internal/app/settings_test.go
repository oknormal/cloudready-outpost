package app

import (
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/ask"
	"github.com/oknormal/cloudready-outpost/internal/control"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
	"github.com/oknormal/cloudready-outpost/internal/view"
)

// Where the window can't open, there is only a menu, without the settings. So whatever the window can set, a command can too.
func TestEachSettingOfTheWindowHasACommand(t *testing.T) {
	r := set(t)
	r.Graphics = func() (bool, bool) { return true, true }
	r.person.Answers <- ask.Yes
	if _, err := r.install(); err != nil {
		t.Fatal(err)
	}
	r.server.Connected(1)
	see := func() view.Settings {
		s, err := r.Store.Load()
		if err != nil {
			t.Fatal(err)
		}
		if len(s.Products) == 0 {
			s.Products = []settings.Product{{ID: "prod_shop"}}
		}
		s.Products[0].Others = protocol.Yes // so that those for agents of others are there
		// Without the sandbox nothing closes the graphics card, so there is no setting for it
		return view.Of(control.State{Settings: s, Sandbox: s.Sandbox, Graphics: !noSandbox()}).Settings
	}
	now, tried := see(), 0
	browser := func(s view.Settings) view.Group {
		return view.Group{Settings: []view.Setting{s.Browser.Use, s.Browser.Preferred}}
	}
	r.must("permissions", "--sandbox", "off", "--other-browser", "Firefox")
	for _, g := range []view.Group{browser(now), now.Permissions, now.Sandbox, now.Others} {
		for _, one := range g.Settings {
			for _, value := range one.Values {
				if _, err := r.do("permissions", "--"+one.ID, value.Value); err != nil {
					t.Errorf("%s %s: %v", one.ID, value.Value, err)
					continue
				}
				tried++
				is := see()
				for _, all := range []view.Group{is.Permissions, is.Sandbox, is.Others, browser(is)} {
					for _, other := range all.Settings {
						if other.ID == one.ID && other.Value != value.Value {
							t.Errorf("%s is %s after %s", one.ID, other.Value, value.Value)
						}
					}
				}
			}
			r.must("permissions", "--"+one.ID, one.Value)
		}
	}
	if tried < 30 {
		t.Error("only", tried, "were tried")
	}
	for _, limit := range []int{1, 12, now.MostAgents} {
		if r.must("limit", strconv.Itoa(limit)); see().Limit != limit {
			t.Error("the limit isn't", limit)
		}
	}
	// The rest of what the window has beside agents
	help := r.must("help")
	for what, command := range map[string]string{
		"folders, and moving projects back": "folders", "refused websites": "websites", "what Outpost tells agents first": "prompt", "products that wait": "connect", "what agents of others ask": "approve",
		"logging in": "login", "logging out": "logout", "ending it": "stop",
	} {
		if !strings.Contains(help, "\n  "+command+" ") {
			t.Errorf("there is no command for %s", what)
		}
	}
}

func TestTheBrowserOfAgents(t *testing.T) {
	if noSandbox() {
		t.Skip("there is no sandbox on this system")
	}
	r := set(t)
	lacks := ""
	r.Browser = func(protocol.Permission) string { return lacks }
	r.person.Answers <- ask.Yes
	if _, err := r.install(); err != nil {
		t.Fatal(err)
	}
	says := func(out string, texts ...string) {
		t.Helper()
		for _, text := range texts {
			if !strings.Contains(out, text) {
				t.Errorf("%q isn't in:\n%s", text, out)
			}
		}
	}

	says(r.must("permissions"), "Browser of agents:\n", "Agents use a browser                               Never\n", "Preferred browser                                  Chrome Headless\n")
	lacks = "There is no Chrome."
	says(r.must("permissions", "--agent-browser", "allow", "--preferred-browser", "debugger"), "Chrome Debugger\n", "\n  There is no Chrome.\n")
	says(r.must("status"), "\n  There is no Chrome.\n")
	for _, not := range [][]string{
		{"--preferred-browser", "other"}, {"--preferred-browser", "other", "--other-browser", "Firefox"}, {"--sandbox", "off", "--preferred-browser", "other"},
		{"--other-browser", "The password is hunter22"}, {"--preferred-browser", "firefox"}, {"--user", "nora", "--agent-browser", "allow"},
	} {
		if out, err := r.do(append([]string{"permissions"}, not...)...); err == nil {
			t.Errorf("%q was taken: %s", not, out)
		}
	}
	// The order doesn't count, because all of it is one change
	says(r.must("permissions", "--preferred-browser", "other", "--other-browser", "Firefox, in\nprofile agents", "--sandbox", "off"), "Preferred browser                                  Other\n", "    > Firefox, in\n    > profile agents\n")
	says(r.must("permissions", "--sandbox", "on"), "The other browser only works with the sandbox off. It is on now. Agents have no browser until you choose another one.\n  Run: outpost permissions --preferred-browser headless\n")
	if log, _ := os.ReadFile(r.Store.Log()); strings.Contains(string(log), "Firefox") {
		t.Errorf("the text is in the log:\n%s", log)
	}
}
