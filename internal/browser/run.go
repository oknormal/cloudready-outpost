package browser

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"time"
)

// guarded is a window with a browser in a sandbox.
type guarded struct {
	*pages
	gate    *gate
	cmd     *exec.Cmd
	closing []func()
	raise   func(use bool) (there bool, err error) // brings the window to the front, where the browser can't
	done    chan struct{}                          // the window is gone
	once    sync.Once
	last    bytes.Buffer  // what the browser said first
	ended   chan struct{} // the sandbox is gone, with all that was in it
	in, out *os.File      // to and from the DevTools of the browser
}

// starter starts programs from one thread that stays: Pdeathsig counts for a thread, and Go ends those.
var starter = sync.OnceValue(func() chan func() {
	c := make(chan func())
	go func() {
		runtime.LockOSThread()
		for f := range c {
			f()
		}
	}()
	return c
})

// run starts the sandbox, and waits until the part in it has checked everything and started the browser.
func (w *guarded) run(ctx context.Context, cmd *exec.Cmd) error {
	var files []*os.File
	pipe := func() (r, wr *os.File, err error) {
		if r, wr, err = os.Pipe(); err == nil {
			files = append(files, r, wr)
		}
		return r, wr, err
	}
	fail := func(err error) error {
		for _, f := range files {
			f.Close()
		}
		return err
	}
	toIt, us, err := pipe()
	if err != nil {
		return fail(err)
	}
	ours, fromIt, err := pipe()
	if err != nil {
		return fail(err)
	}
	alive, hold, err := pipe()
	if err != nil {
		return fail(err)
	}
	said, saying, err := pipe()
	if err != nil {
		return fail(err)
	}
	cmd.ExtraFiles = []*os.File{toIt, fromIt, alive, saying}
	cmd.Stderr = &first{to: &w.last}
	cmd.WaitDelay = 2 * time.Second
	result := make(chan error)
	starter() <- func() { result <- cmd.Start() }
	if err := <-result; err != nil {
		return fail(err)
	}
	for _, f := range cmd.ExtraFiles {
		f.Close()
	}
	w.cmd, w.ended = cmd, make(chan struct{})
	w.closing = append(w.closing, func() { hold.Close(); us.Close(); ours.Close() })
	go func() {
		defer close(w.ended)
		cmd.Wait()
		w.once.Do(func() { close(w.done) })
	}()
	defer said.Close()
	limit, _ := ctx.Deadline()
	said.SetReadDeadline(limit)
	defer context.AfterFunc(ctx, func() { said.SetReadDeadline(time.Now()) })()
	answer, err := io.ReadAll(io.LimitReader(said, 2000))
	if string(answer) != "ok" {
		if len(answer) > 0 {
			return errors.New(string(answer))
		}
		w.kill()
		<-w.ended
		if p := unboxed(w.last.String()); p != "" {
			return p
		}
		return fmt.Errorf("the sandbox of the browser doesn't work: %s (%v)", strings.TrimSpace(w.last.String()), err)
	}
	w.in, w.out = us, ours
	return nil
}

// follow is for a window that shows a page: it is over when its last page is.
func (w *guarded) follow() {
	w.pages = newPages(w.in, w.out)
	go func() {
		select {
		case <-w.pages.empty: // the person closed the last one
		case <-w.pages.over:
		case <-w.done:
			return
		}
		w.kill()
	}()
}

// opened is for the first page. When that fails, what the browser said is worth more: it doesn't start without a sandbox of its own, for example.
func (w *guarded) opened(port int) error {
	if err := w.open(port); err != nil {
		return w.why(err)
	}
	return nil
}

// why is for a browser that started and doesn't answer. It ends it.
func (w *guarded) why(err error) error {
	w.kill()
	<-w.ended
	if p := unboxed(w.last.String()); p != "" {
		return p
	}
	return fmt.Errorf("%w. The browser said: %q", err, strings.TrimSpace(w.last.String()))
}

// appears brings a new window to where the person sees it, without the keyboard.
func (w *guarded) appears() {
	if w.raise == nil {
		return
	}
	go func() { // once, when it appears: it isn't there yet
		for range 20 {
			if there, err := w.raise(false); there || err != nil {
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
	}()
}

// unboxed finds out from what was said whether the system doesn't let bwrap or the browser make a sandbox. The browser ends by itself then.
func unboxed(said string) Problem {
	const status = ". \"outpost status\" says what is missing"
	switch {
	case strings.HasPrefix(said, "bwrap: "):
		said, _, _ = strings.Cut(said, "\n")
		return Problem("the system doesn't let Outpost make the sandbox of the browser (" + said + ")" + status)
	case strings.Contains(said, "No usable sandbox"), strings.Contains(said, "run without sandboxing"):
		return Problem("the system doesn't let the browser make its own sandbox, and without that it isn't started" + status)
	}
	return ""
}

// first keeps the beginning of what a program says.
type first struct{ to *bytes.Buffer }

func (f *first) Write(p []byte) (int, error) {
	f.to.Write(p[:min(len(p), max(0, 2000-f.to.Len()))])
	return len(p), nil
}

func (w *guarded) front() error {
	err := w.pages.front()
	if err == nil && w.raise != nil {
		_, err = w.raise(true)
	}
	return err
}

func (w *guarded) gone() <-chan struct{} { return w.done }

// close ends the browser, and only returns when nothing of it is left. It can be called more than once.
func (w *guarded) close() {
	if w.cmd != nil {
		select {
		case <-w.ended:
		default:
			w.kill()
			<-w.ended
		}
	}
	for _, f := range w.closing {
		f()
	}
	if w.gate != nil {
		w.gate.close()
	}
}
