package app

import (
	"bytes"
	"strings"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/window"
)

func TestSSHChecks(t *testing.T) {
	for _, live := range []bool{false, true} {
		var out bytes.Buffer
		p := newTestProgress(&out)
		p.live = live
		c := []window.Check{{ID: "start", State: "passed", Label: "Start"}, {ID: "tools", State: "active", Label: "Tools"}, {ID: "resume", State: "pending", Label: "Resume"}}
		p.show(c)
		p.show(c)
		c[1].State = "failed"
		c[1].Detail = "Enable MCP"
		p.show(c)
		p.show(c)
		p.clear()
		s := out.String()
		if strings.Count(s, "✓ Start") != 1 || strings.Count(s, "✗ Tools") != 1 || strings.Count(s, "Enable MCP") != 1 || strings.Contains(s, "Resume") || strings.Contains(s, "\033") != live || live && !strings.Contains(s, "⠙") || !live && strings.Count(s, "… Tools") != 1 {
			t.Fatal(s)
		}
	}
}

func TestAccessColors(t *testing.T) {
	t.Setenv("NO_COLOR", "")
	var out bytes.Buffer
	p := newTestProgress(&out)
	p.live = true
	p.show([]window.Check{{ID: "command", Label: "Command access", State: "asked"}, {ID: "edit", Label: "File editing", State: "blocked"}})
	for _, want := range []string{"\033[33m! Command access — Asked", "\033[31m✗ File editing — Blocked"} {
		if !strings.Contains(out.String(), want) {
			t.Fatal(out.String())
		}
	}
}
