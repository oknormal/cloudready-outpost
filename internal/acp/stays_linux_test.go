package acp

import (
	"fmt"
	"os"
	"runtime"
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
	r.start()
	stays(t, 20, func(i int) {
		word := fmt.Sprintf("TURN-%d-", i)
		r.Say("quill tool outpost push {\"branch\":\"none\"}\nquill say " + word)
		r.answers(word)
		fake.Eventually(t, "it listens", func() bool { return !r.busy() })
	})
}

func TestNothingStaysOfAnAgent(t *testing.T) {
	r := computer(t, false)
	stays(t, 10, func(i int) {
		r.start()
		word := fmt.Sprintf("AGENT-%d-", i)
		r.Say("quill say " + word)
		r.answers(word)
		r.stop()
		r.ends()
	})
}
