package main

import (
	"syscall"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/settings"
)

// An Outpost that updates itself goes by these three: how a new one names its version, that it says when it is connected, and how it ends.
func TestTheProgramRuns(t *testing.T) {
	c := install(t, "1.2.3", "1.2.3", t.TempDir(), func(*settings.Settings) {})
	if is := c.installed(); is != "1.2.3" {
		t.Errorf("its version is %q", is)
	}
	for n := range 2 {
		c.run()
		c.eventually("it is connected", c.connected)
		if hello := c.server.Connected(n + 1); hello.Version != "1.2.3" {
			t.Errorf("it says %+v", hello)
		}
		c.command.Process.Signal(syscall.SIGTERM)
		if err := c.command.Wait(); err != nil {
			t.Errorf("it ended with %v", err)
		}
	}
	if _, err := c.say(`{"do":"look"}`); err == nil {
		t.Error("its socket still answers")
	}
	if c.logged(credential) || !c.logged("Connected to CloudReady") {
		t.Error("the log has the key, or doesn't say that it was connected")
	}
}
