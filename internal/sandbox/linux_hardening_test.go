//go:build linux

package sandbox

import (
	"strings"
	"testing"
)

func TestPastaFilter(t *testing.T) {
	var out strings.Builder
	f := &pastaFilter{dst: &out}
	for _, part := range []string{"Couldn't get any name", "server address\nNo routable interface for IPv6\n", "first\n", "No routable interface for IPv6\n"} {
		f.Write([]byte(part))
	}
	if out.String() != "first\nNo routable interface for IPv6\n" {
		t.Errorf("%q", out.String())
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
