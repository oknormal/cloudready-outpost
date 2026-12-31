package app

import (
	"fmt"
	"io"
	"os"
	"reflect"
	"strings"

	"github.com/oknormal/cloudready-outpost/internal/window"
)

// A terminal rewrites only the active line. Redirected output records transitions once.
type testProgress struct {
	out      io.Writer
	live     bool
	frame    int
	previous map[string]window.Check
	spinning bool
}

func newTestProgress(out io.Writer) *testProgress {
	p := &testProgress{out: out, previous: map[string]window.Check{}}
	if f, ok := out.(*os.File); ok && os.Getenv("TERM") != "" && os.Getenv("TERM") != "dumb" {
		info, err := f.Stat()
		p.live = err == nil && info.Mode()&os.ModeCharDevice != 0
	}
	return p
}
func (p *testProgress) clear() {
	if p.spinning {
		fmt.Fprint(p.out, "\r\033[K")
		p.spinning = false
	}
}
func (p *testProgress) show(checks []window.Check) {
	p.clear()
	active := ""
	var lines []window.Check
	for _, c := range checks {
		rows := c.Commands
		c.Commands = nil
		lines = append(lines, c)
		for _, row := range rows {
			row.ID = "command/" + row.Label
			row.Label = "  " + row.Label
			if row.PolicyOnly {
				row.Label += " (policy only)"
			}
			lines = append(lines, row)
		}
	}
	for _, c := range lines {
		old := p.previous[c.ID]
		p.previous[c.ID] = c
		if c.State == "active" && p.live {
			active = c.Label
			continue
		}
		if reflect.DeepEqual(c, old) || c.State == "pending" {
			continue
		}
		mark := map[string]string{"queued": "✓", "passed": "✓", "failed": "✗", "blocked": "✗", "asked": "!", "unknown": "?", "unsupported": "–", "active": "…"}[c.State]
		line := mark + " " + c.Label
		switch c.State {
		case "passed":
			if c.ID == "steer" {
				line += " — Immediate"
			}
		case "queued":
			line += " — Queued"
		case "asked":
			line += " — Asked"
		case "blocked":
			line += " — Blocked"
		case "unsupported":
			line += " — Unsupported"
		case "unknown":
			line += " — Not verified"
		}
		if p.live && os.Getenv("NO_COLOR") == "" {
			if color := map[string]string{"blocked": "31", "failed": "31", "asked": "33", "queued": "32", "passed": "32"}[c.State]; color != "" {
				line = "\033[" + color + "m" + line + "\033[0m"
			}
		}
		fmt.Fprintln(p.out, line)

		if c.Detail != "" {
			fmt.Fprintln(p.out, "  "+strings.ReplaceAll(c.Detail, "\n", "\n  "))
		}
		if c.Prompt != "" {
			fmt.Fprintln(p.out, "  Ask your agent — "+c.Prompt)
		}
	}
	if active != "" {
		frames := []rune("⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏")
		fmt.Fprintf(p.out, "%c %s", frames[p.frame%len(frames)], active)
		p.frame++
		p.spinning = true
	}
}
