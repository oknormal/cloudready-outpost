package settings

import (
	"errors"
	"regexp"

	"github.com/oknormal/cloudready-outpost/internal/protocol"
)

// Browser is the browser that agents can use themselves. It has nothing to do with the window in which they show a page, which BrowserLocalhost and
// BrowserInternet are about.
type Browser struct {
	// Use is Allow or Never.
	Use protocol.Permission `json:"use"`
	// Preferred is Headless, Debugger or Other.
	Preferred protocol.Permission `json:"preferred"`
	// Other is how agents start and reach the browser of the person, in their words. It is only told to agents that have it, never to CloudReady.
	Other string `json:"other"`
}

// The browsers that the person can prefer. Outpost starts the first two.
const (
	Headless protocol.Permission = "headless"
	Debugger protocol.Permission = "debugger"
	Other    protocol.Permission = "other"
)

// The flags of the two choices about the browser of agents.
const (
	AgentBrowser     = "agent-browser"
	PreferredBrowser = "preferred-browser"
)

// IsZero has the settings stay without it while nobody chose anything, so that a version of Outpost from before it can read them.
func (b Browser) IsZero() bool {
	return (b.Use == "" || b.Use == protocol.Never) && (b.Preferred == "" || b.Preferred == Headless) && b.Other == ""
}

// Closed says that the person allowed a browser, and that no agent has one all the same: the sandbox was turned on after Other was chosen.
func (b Browser) Closed(sandbox protocol.Sandbox) bool {
	return b.Use == protocol.Allow && b.Preferred == Other && sandbox == protocol.SandboxOn
}

// OfBrowser says that the choice is about the browser of agents.
func (c Choice) OfBrowser() bool { return c.Flag == AgentBrowser || c.Flag == PreferredBrowser }

// SetOtherBrowser changes what the person tells their agents about their own browser.
func (s *Settings) SetOtherBrowser(text string) error {
	text = tidy(text)
	if err := checkOther(text); err != nil {
		return err
	}
	s.Browser.Other = text
	return nil
}

func checkOther(text string) error {
	if err := protocol.CheckWords("the text about the other browser", text); err != nil {
		return err
	}
	if key.MatchString(text) {
		return errors.New("there is something like a password or a key in the text about the other browser. Take it out, and write where agents find it instead")
	}
	return nil
}

// key fits what looks like a password or a key: those of known services, and what is said to be one.
var key = regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY|\b(gh[pousr]_|github_pat_|glpat-|xox[abprs]-|sk-|sk_live_|rk_live_|AKIA|ASIA|AIza|eyJ)[A-Za-z0-9_-]{12,}|` +
	`(?i:\b(password|passphrase|secret|token|api[ _-]?key)\s*(is|:|=)\s*["']?[^\s"'~/.$<{]\S*\d)|(?i:\b(pin|code)\s*(is|:|=)\s*["']?\d{4,})|://[^\s/:@]+:[^\s/@]+@`)

// BrowserFits says what is wrong with the browser that was chosen, after `before` became these settings. That Other was chosen earlier, and the sandbox was
// turned on since, isn't wrong: then agents have no browser until the person chooses another one.
func (s Settings) BrowserFits(before Settings, sandbox protocol.Sandbox) error {
	if s.Browser.Preferred == Other && before.Browser.Preferred != Other && sandbox == protocol.SandboxOn {
		return errors.New("another browser than those of Outpost only works with the sandbox off. It is on now")
	}
	return nil
}

func (b Browser) check() error {
	if b.Preferred == Other && b.Other == "" {
		return errors.New("write first how agents start the other browser and connect to it")
	}
	return checkOther(b.Other)
}
