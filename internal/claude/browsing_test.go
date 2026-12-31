package claude

import (
	"strings"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

func browses(preferred protocol.Permission, mode protocol.BrowserMode) agents.Job {
	job := agents.Job{Settings: settings.Defaults(), Sandbox: protocol.SandboxOn, Browser: protocol.ForBrowser{Mode: mode}}
	job.Settings.Browser = settings.Browser{Use: protocol.Allow, Preferred: preferred}
	return job
}

// Whoever may not use a browser isn't offered the tool, and hears why when it calls it all the same.
func TestNoToolForABrowser(t *testing.T) {
	for name, c := range map[string]struct {
		job   agents.Job
		boxed bool
		want  string
	}{
		"off here":                {agents.Job{Settings: settings.Defaults(), Browser: protocol.ForBrowser{Mode: protocol.BrowserWrite}}, false, "It is off for agents on this computer"},
		"off in CloudReady":       {browses(settings.Headless, protocol.BrowserOff), false, "is off for agents of this product"},
		"other":                   {browses(settings.Other, protocol.BrowserWrite), false, "Outpost starts no browser"},
		"other, with the sandbox": {browses(settings.Other, protocol.BrowserWrite), true, "only works with the sandbox off"},
	} {
		t.Run(name, func(t *testing.T) {
			r := computer(t, c.boxed)
			r.job.Settings.Browser, r.job.Browser = c.job.Settings.Browser, c.job.Browser
			r.start()
			if strings.Contains(r.tools(), `"browser"`) || strings.Contains(r.tools(), `"close_browser"`) {
				t.Error("it has the tool")
			}
			for _, tool := range []string{"browser", "close_browser"} {
				if text, ok := r.tool(tool, nil); ok || !strings.Contains(text, c.want) {
					t.Error(text)
				}
				if text, ok := r.use(tool, nil); ok || !strings.Contains(text, c.want) { // also without asking first
					t.Error(text)
				}
			}
		})
	}
}
