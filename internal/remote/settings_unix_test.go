//go:build !windows

package remote

import (
	"context"
	"syscall"
	"testing"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/fake/hub"
)

func TestSettingsDoNotHangOnPipeInclude(t *testing.T) {
	r := set(t, nil)
	pipe := t.TempDir() + "/include.cfg"
	if err := syscall.Mkfifo(pipe, 0o600); err != nil {
		t.Fatal(err)
	}
	hub.Git(t, r.folder, "config", "include.path", pipe)
	ctx, over := context.WithTimeout(t.Context(), 2*time.Second)
	defer over()
	done := make(chan struct{})
	go func() {
		defer close(done)
		r.only(ctx, r.repositories[0])
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("reading git settings hung on a FIFO include")
	}
	if ctx.Err() != nil {
		t.Fatalf("reading git settings hit timeout: %v", ctx.Err())
	}
}
