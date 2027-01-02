package claude

import (
	"fmt"
	"os"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/fake"
)

// stays does something many times, and fails when goroutines or open files of this program grow with it: Outpost runs for weeks.
func stays(t *testing.T, times int, do func(i int)) {
	t.Helper()
	now := func() (goroutines, files int) {
		open, err := os.ReadDir("/proc/self/fd")
		if err != nil {
			t.Fatal(err)
		}
		return runtime.NumGoroutine(), len(open)
	}
	for i := range 3 {
		do(i)
	}
	goroutines, files := now()
	for i := range times {
		do(i + 3)
	}
	more, opened := now()
	for end := time.Now().Add(5 * time.Second); (more >= goroutines+times/2 || opened >= files+times/2) && time.Now().Before(end); more, opened = now() {
		time.Sleep(20 * time.Millisecond)
	}
	if more >= goroutines+times/2 || opened >= files+times/2 {
		all := make([]byte, 1<<20)
		t.Errorf("after %d more there are %d goroutines and %d open files, and there were %d and %d\n%s", times, more, opened, goroutines, files, all[:runtime.Stack(all, true)])
	}
}

func TestNothingStaysOfATurn(t *testing.T) {
	r := computer(t, false)
	cloud := fake.NewChat(t)
	cloud.EnableTurns()
	r.runner.Version = "test"
	r.write(".claude/version", "2.1.358 (Claude Code)")
	r.job.Address = cloud.Address("FIRSTKEY")
	r.host.base = cloud.URL
	r.start()
	stays(t, 20, func(i int) {
		cloud.Say(fmt.Sprintf("Message %d", i))
		said := func(text string) {
			t.Helper()
			fake.Eventually(t, text, func() bool {
				return slices.ContainsFunc(cloud.Said(), func(s string) bool { return strings.Contains(s, text) })
			})
		}
		said(fmt.Sprintf(`"state":"started","delivery":"delivery-%d"`, i+1))
		r.says(map[string]any{"type": "result", "subtype": "success", "terminal_reason": "completed", "result": fmt.Sprintf("ANSWER-%d-", i)})
		said(fmt.Sprintf("ANSWER-%d-", i))
	})
}

func TestNothingStaysOfAnAgent(t *testing.T) {
	r := computer(t, false)
	stays(t, 10, func(i int) {
		r.start()
		r.run(fmt.Sprintf("echo %d", i))
		r.stop()
		r.ends()
	})
}
