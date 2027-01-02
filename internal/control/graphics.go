package control

import (
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

// offersGraphics says whether the setting for the graphics card changes something here.
func (config Config) offersGraphics() bool {
	if config.Graphics == nil || config.NoSandbox {
		return false
	}
	there, closes := config.Graphics()
	return there && closes
}

// graphics says whether agents with these settings can use the graphics card. Without the sandbox, nothing closes it.
func (c *Control) graphics(s settings.Settings) bool {
	if c.config.Graphics == nil {
		return false
	}
	there, closes := c.config.Graphics()
	return there && (!closes || s.Graphics == protocol.Allow || c.sandbox(s) != protocol.SandboxOn)
}
