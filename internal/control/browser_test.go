package control_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/ask"
	"github.com/oknormal/cloudready-outpost/internal/fake"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

func browsing(preferred protocol.Permission) func(*settings.Settings) {
	return func(s *settings.Settings) { s.Browser.Use, s.Browser.Preferred = protocol.Allow, preferred }
}

func TestWhatCloudReadyHearsAboutTheBrowser(t *testing.T) {
	for name, test := range map[string]struct {
		change func(*settings.Settings)
		lacks  string
		want   protocol.AgentBrowser
	}{
		"at first":                  {nil, "", protocol.NoAgentBrowser},
		"headless":                  {browsing(settings.Headless), "", protocol.HeadlessBrowser},
		"debugger":                  {browsing(settings.Debugger), "", protocol.DebuggerBrowser},
		"off, with a preferred one": {func(s *settings.Settings) { s.Browser.Preferred = settings.Debugger }, "", protocol.NoAgentBrowser},
		"no Chrome":                 {browsing(settings.Headless), "There is no Chrome.", protocol.MissingBrowser},
		"other": {func(s *settings.Settings) {
			browsing(settings.Other)(s)
			s.Sandbox, s.Browser.Other = protocol.SandboxOff, "Firefox at port 9222"
		}, "There is no Chrome.", protocol.OtherBrowser},
	} {
		t.Run(name, func(t *testing.T) {
			r := &trial{lacks: func(protocol.Permission) string { return test.lacks }}
			r.set(t, test.change)
			if hello := r.server.Connected(1); hello.AgentBrowser != test.want {
				t.Errorf("%q", hello.AgentBrowser)
			}
			// Turned on or off, it hears that too
			if err := r.Change("a test", func(s *settings.Settings) error {
				if s.Browser.Use == protocol.Allow {
					s.Browser.Use = protocol.Never
				} else {
					s.Browser = settings.Browser{Use: protocol.Allow, Preferred: settings.Headless}
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			if hello := r.server.Connected(2); (hello.AgentBrowser == protocol.NoAgentBrowser) != (test.want != protocol.NoAgentBrowser) {
				t.Errorf("%q", hello.AgentBrowser)
			}
			r.quit()
			if strings.Contains(r.log(), "9222") {
				t.Error("the text is in the log")
			}
		})
	}
}

// The mode of a Start only takes away, and what is written with it is nowhere on this computer.
func TestTheBrowserOfAStart(t *testing.T) {
	const words = "Log in at the staff entrance first."
	r := &trial{lacks: func(protocol.Permission) string { return "" }}
	r.set(t, func(s *settings.Settings) { sharing(s); browsing(settings.Debugger)(s) })
	r.server.Connected(1)
	for n, test := range []struct {
		start protocol.Start
		mode  protocol.BrowserMode
		want  protocol.Permission
	}{
		{start(1), protocol.BrowserOff, ""},
		{start(2), protocol.BrowserRead, settings.Debugger},
		{start(3), protocol.BrowserWrite, settings.Debugger},
		{ofNora(4), protocol.BrowserWrite, settings.Headless}, // never the window
	} {
		test.start.Browser = protocol.ForBrowser{Mode: test.mode, Instructions: words}
		r.server.Send(test.start)
		job := r.runner.Agent(t, n+1).Job
		if job.Browses() != test.want || job.Browser != test.start.Browser {
			t.Errorf("%s: %q %+v", job.Start, job.Browses(), job.Browser)
		}
	}
	if files := r.written("staff entrance"); files != nil {
		t.Error("it is written down: ", files)
	}
	r.quit()
	if strings.Contains(r.log(), "staff entrance") {
		t.Error("it is in the log")
	}
}

// An older CloudReady sends no mode, so nobody has a browser then, whatever the settings say.
func TestNoBrowserWithAnOlderCloudReady(t *testing.T) {
	r := &trial{lacks: func(protocol.Permission) string { return "" }}
	r.set(t, browsing(settings.Headless))
	r.server.Connected(1)
	r.server.Speaks(protocol.Browsing - 1)
	r.server.Drop()
	if hello := r.server.Connected(2); hello.AgentBrowser != "" || hello.Protocol != protocol.Browsing-1 {
		t.Errorf("%+v", hello)
	}
	r.server.Send(start(1))
	if job := r.runner.Agent(t, 1).Job; job.Browses() != "" {
		t.Errorf("%q", job.Browses())
	}
}

// A mode can't turn on what is off here.
func TestAModeOpensNothing(t *testing.T) {
	r := set(t, nil)
	r.server.Connected(1)
	m := start(1)
	m.Browser.Mode = protocol.BrowserWrite
	r.server.Send(m)
	if job := r.runner.Agent(t, 1).Job; job.Browses() != "" || job.Settings.Browser.Use != protocol.Never {
		t.Errorf("%+v", job)
	}
}

// Where the person signed in for the agents of a product goes with the product.
func TestTheProfileGoesWithItsProduct(t *testing.T) {
	r := set(t, nil)
	r.server.Connected(1)
	profile := r.store.BrowserOf(fake.Product.ID)
	if !strings.HasPrefix(profile, r.store.Browser()+string(filepath.Separator)) || r.store.BrowserOf("../x") == r.store.BrowserOf("x") || strings.Contains(filepath.Base(r.store.BrowserOf("../x")), "x") {
		t.Error(profile)
	}
	if err := os.MkdirAll(filepath.Join(profile, "Default"), 0o700); err != nil {
		t.Fatal(err)
	}
	r.server.Has()
	r.server.Drop()
	fake.Eventually(t, "it is gone", func() bool { _, err := os.Stat(profile); return err != nil })
}

// One that is connected again while its last agent still ends keeps its profile: the next agent can have it open.
func TestTheProfileOfAProductThatIsBack(t *testing.T) {
	r, end := set(t, nil), make(chan struct{})
	r.server.Connected(1)
	r.server.Has(shop)
	r.runner.Before(func(ctx context.Context, _ agents.Job) error { // it takes a while to end
		<-ctx.Done()
		<-end
		return ctx.Err()
	})
	r.server.Send(start(1))
	r.states("start_1", "starting")
	profile := r.store.BrowserOf(shop.ID)
	if err := os.MkdirAll(filepath.Join(profile, "Default"), 0o700); err != nil {
		t.Fatal(err)
	}
	r.server.Has()
	fake.Eventually(t, "it is disconnected", func() bool { return r.product(shop.ID).ID == "" })
	r.server.Has(shop)
	r.asks(1)
	r.person.Answers <- ask.Yes
	r.asks(2)
	r.person.Answers <- ask.Yes
	fake.Eventually(t, "it is connected again", func() bool { return r.product(shop.ID).ID != "" })
	close(end)
	r.states("start_1", "starting stopped")
	fake.Never(t, "the profile is deleted", func() bool { _, err := os.Stat(profile); return err != nil })
	r.server.Has()
	fake.Eventually(t, "nothing of it is left", func() bool { left, _ := os.ReadDir(r.store.Browser()); return len(left) == 0 })
}

// One that was left, because Outpost ended before it was deleted.
func TestAProfileThatWasLeft(t *testing.T) {
	r := &trial{}
	r.set(t, nil)
	r.server.Connected(1)
	left, stays := r.store.BrowserOf("prod_gone"), r.store.BrowserOf(fake.Product.ID)
	for _, profile := range []string{left, stays} {
		if err := os.MkdirAll(filepath.Join(profile, "Default"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	r.again(2)
	if _, err := os.Stat(left); err == nil {
		t.Error("it stays")
	}
	if _, err := os.Stat(stays); err != nil {
		t.Error(err)
	}
}
