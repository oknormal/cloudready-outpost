//go:build linux

package sandbox

import (
	"strings"
	"sync"
	"testing"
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
