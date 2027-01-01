//go:build linux

package sandbox

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestSharedStdoutStderrLockedWriterNoRace(t *testing.T) {
	var b strings.Builder
	if !sameWriter(&b, &b) {
		t.Fatal("expected sameWriter to match identical builder pointers")
	}
	var other strings.Builder
	if sameWriter(&b, &other) {
		t.Fatal("expected sameWriter to distinguish different builders")
	}
	if sameWriter(nil, &b) || sameWriter(&b, nil) {
		t.Fatal("expected sameWriter(nil, ...) to be false")
	}

	shared := &lockedWriter{w: &b}
	stderr := &pastaFilter{dst: shared}
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for range 200 {
			shared.Write([]byte("stdout line\n"))
		}
	}()
	go func() {
		defer wg.Done()
		stderr.Write([]byte("Couldn't get any nameserver address\n"))
		stderr.Write([]byte("No routable interface for IPv6\n"))
		for range 200 {
			stderr.Write([]byte("stderr line\n"))
		}
	}()
	wg.Wait()
	got := b.String()
	if strings.Contains(got, "Couldn't get any nameserver address") || strings.Contains(got, "No routable interface") {
		t.Fatalf("pasta noise leaked into output: %q", got)
	}
	if strings.Count(got, "stdout line\n") != 200 || strings.Count(got, "stderr line\n") != 200 {
		t.Fatalf("lost lines under concurrent shared stdout/stderr writes: stdout=%d stderr=%d",
			strings.Count(got, "stdout line\n"), strings.Count(got, "stderr line\n"))
	}
}

func TestPastaFilterBoundsUnboundedLineWithoutNewline(t *testing.T) {
	var out strings.Builder
	f := &pastaFilter{dst: &out}
	prefix := "No routable interface for IPv"
	if n, err := f.Write([]byte(prefix)); err != nil || n != len(prefix) {
		t.Fatalf("write prefix failed: n=%d err=%v", n, err)
	}
	if f.done || out.Len() != 0 {
		t.Fatalf("expected prefix to stay buffered, done=%v out=%q", f.done, out.String())
	}
	pad := strings.Repeat("x", 120)
	if n, err := f.Write([]byte(pad)); err != nil || n != len(pad) {
		t.Fatalf("write pad failed: n=%d err=%v", n, err)
	}
	if !f.done {
		t.Fatal("expected pastaFilter to flush and finish once buffer exceeded 128 bytes without newline")
	}
	if len(f.buf) != 0 {
		t.Fatalf("expected f.buf to be cleared, got len=%d", len(f.buf))
	}
	if out.String() != prefix+pad {
		t.Fatalf("unexpected flushed output: got %q", out.String())
	}
	if _, err := f.Write([]byte("tail")); err != nil {
		t.Fatal(err)
	}
	if out.String() != prefix+pad+"tail" {
		t.Fatalf("subsequent write not forwarded directly: got %q", out.String())
	}
}

func TestServeStderrFDHandOffAndEarlyCleanup(t *testing.T) {
	// Use a deep directory (> 108 bytes) to exercise /proc/self/fd short-path
	// Unix socket bind and dial.
	deepDir := filepath.Join(t.TempDir(), strings.Repeat("d", 60), strings.Repeat("e", 60))
	if err := os.MkdirAll(deepDir, 0o700); err != nil {
		t.Fatal(err)
	}

	target, err := os.CreateTemp(t.TempDir(), "stderr-target-")
	if err != nil {
		t.Fatal(err)
	}
	defer target.Close()

	// 1. Handoff succeeds and writes through received FD land in target file.
	sockName, closeStderr, err := serveStderrFD(deepDir, target)
	if err != nil {
		t.Fatalf("serveStderrFD failed: %v", err)
	}
	fd, err := receiveStderrFD(deepDir, sockName)
	if err != nil {
		closeStderr()
		t.Fatalf("receiveStderrFD failed: %v", err)
	}
	received := os.NewFile(uintptr(fd), "received-stderr")
	if _, err := received.WriteString("HANDOFF_OK\n"); err != nil {
		received.Close()
		closeStderr()
		t.Fatalf("write to received FD failed: %v", err)
	}
	received.Close()
	closeStderr()

	if _, err := os.Stat(filepath.Join(deepDir, sockName)); !os.IsNotExist(err) {
		t.Fatalf("expected socket file to be removed after cleanup, got err=%v", err)
	}
	got, err := os.ReadFile(target.Name())
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "HANDOFF_OK\n" {
		t.Fatalf("unexpected target contents: %q", got)
	}

	// 2. Early cleanup (without any client ever connecting) must not hang and
	// must remove the socket file cleanly.
	sockName2, closeStderr2, err := serveStderrFD(deepDir, target)
	if err != nil {
		t.Fatalf("second serveStderrFD failed: %v", err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		closeStderr2()
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("closeStderr hung when no client connected")
	}
	if _, err := os.Stat(filepath.Join(deepDir, sockName2)); !os.IsNotExist(err) {
		t.Fatalf("expected unused socket file to be removed, got err=%v", err)
	}
}
