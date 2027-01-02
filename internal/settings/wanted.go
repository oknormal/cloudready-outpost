package settings

import (
	"fmt"
	"slices"
	"strconv"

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
