package app

import (
	"fmt"
	"io"
	"os"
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
	for _, c := range checks {
		old := p.previous[c.ID]
		p.previous[c.ID] = c
		if c.State == "active" && p.live {
			active = c.Label
			continue
		}
		if c == old || c.State == "pending" {
			continue
		}
		mark := map[string]string{"passed": "✓", "failed": "✗", "unknown": "?", "unsupported": "–", "active": "…"}[c.State]
		fmt.Fprintln(p.out, mark, c.Label)
		if c.Detail != "" {
			fmt.Fprintln(p.out, "  "+strings.Join(strings.Fields(c.Detail), " "))
		}
	}
	if active != "" {
		frames := []rune("⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏")
		fmt.Fprintf(p.out, "%c %s", frames[p.frame%len(frames)], active)
		p.frame++
		p.spinning = true
	}
}
