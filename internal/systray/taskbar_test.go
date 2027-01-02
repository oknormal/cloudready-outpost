//go:build windows

package systray

import (
	"runtime"
	"sync"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// taskbar is that of Explorer.
type taskbar struct {
	mu    sync.Mutex
	away  bool // it isn't there yet, or is busy
	slow  bool // it does what it is told, and answers too late
	icon  bool
	heard []uintptr
}

func (b *taskbar) Call(args ...uintptr) (uintptr, uintptr, error) {
	const add, modify, remove = 0, 1, 2
	b.mu.Lock()
	defer b.mu.Unlock()
	b.heard = append(b.heard, args[0])
	if b.away || b.icon == (args[0] == add) {
		return 0, 0, windows.ERROR_TIMEOUT
	}
	b.icon = args[0] != remove
	if b.slow {
		b.slow = false
		return 0, 0, windows.ERROR_TIMEOUT
	}
	return 1, 0, nil
}

func (b *taskbar) set(do func()) { b.mu.Lock(); defer b.mu.Unlock(); do() }

func (b *taskbar) has(icon bool) bool {
	for range 100 {
		b.mu.Lock()
		is := b.icon
		b.mu.Unlock()
		if is == icon {
			return true
		}
		time.Sleep(20 * time.Millisecond)
	}
	return false
}

// A program can show its icon only once, so this is one test.
func TestTheTaskbarComesLater(t *testing.T) {
	b := &taskbar{away: true}
	pShellNotifyIcon, notYet = b, 50
	ready, ended := make(chan struct{}), make(chan struct{})
	go func() {
		runtime.LockOSThread() // its window belongs to this thread
		defer close(ended)
		Run(func() { close(ready) }, nil)
	}()
	select {
	case <-ready:
	case <-ended:
		t.Fatal("without a taskbar, it ended and nobody heard of it")
	}
	SetTooltip("Outpost")
	b.set(func() { b.away = false })
	if !b.has(true) {
		t.Fatal("the icon isn't there, although the taskbar is")
	}
	quiet := func() (n int) { time.Sleep(200 * time.Millisecond); b.set(func() { n = len(b.heard) }); return n }
	if n := quiet(); quiet() != n {
		t.Error("it is added again and again")
	}

	send := func(message uint32) {
		if result, _, err := pPostMessage.Call(uintptr(wt.window), uintptr(message), 0, 0); result == 0 {
			t.Fatal(err)
		}
	}
	b.set(func() { b.icon, b.slow = false, true }) // Explorer started anew, and is busy
	send(wt.wmTaskbarCreated)
	if quiet(); !b.has(true) {
		t.Error("the icon didn't come back")
	}
	if n := quiet(); quiet() != n {
		t.Error("an icon that is there is added again and again")
	}

	const WM_ENDSESSION = 0x0016
	send(WM_ENDSESSION)
	if quiet(); !b.has(true) {
		t.Error("the icon is gone after a shutdown that was called off")
	}

	Quit()
	<-ended
	if !b.has(false) {
		t.Error("the icon is still there")
	}
}
