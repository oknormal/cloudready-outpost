package control

import (
	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

// Which browser an agent has takes two that agree: the settings here, and the mode in its Start, which can only take it away. See agents.Job.Browses.

// agentBrowser is what CloudReady hears about the browser of agents. That Other doesn't work while the sandbox is on, CloudReady sees for itself.
func (config Config) agentBrowser(s settings.Settings) protocol.AgentBrowser {
	switch {
	case s.Browser.Use != protocol.Allow:
		return protocol.NoAgentBrowser
	case s.Browser.Preferred == settings.Other:
		return protocol.OtherBrowser
	case config.lacksFor(s.Browser.Preferred) != "":
		return protocol.MissingBrowser
	case s.Browser.Preferred == settings.Debugger:
		return protocol.DebuggerBrowser
	}
	return protocol.HeadlessBrowser
}

// lacksFor is what is in the way of a browser that Outpost starts, for the person, or nothing.
func (config Config) lacksFor(preferred protocol.Permission) string {
	if config.Browser == nil {
		return "Outpost can’t start a browser for agents on this system."
	}
	return config.Browser(preferred)
}

// browses is the browser of an agent if it started with these settings, with what the person wrote about it.
func (c *Control) browses(a *agent, s settings.Settings) (protocol.Permission, string) {
	has := agents.Job{By: a.by, Settings: s, Sandbox: c.sandbox(s), Browser: a.browser}.Browses()
	if has != settings.Other {
		return has, ""
	}
	return has, s.Browser.Other
}
