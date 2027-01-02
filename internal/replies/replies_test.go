package replies

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/acp"
	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/hold"
	"github.com/oknormal/cloudready-outpost/internal/keep"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

func TestMain(m *testing.M) {
	hold.Hook()
	os.Exit(m.Run())
}

func TestStdoutIsNotInError(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script fixture")
	}
	dir := t.TempDir()
	script := filepath.Join(dir, "quill")
	body := `#!/bin/sh
case "$1" in
  hang) printf 'MESSAGE-TEXT-456 with SECRET-KEY-123\n'; sleep 10 ;;
  fail) printf 'MESSAGE-TEXT-456 with SECRET-KEY-123\n'; exit 1 ;;
esac
`
	if err := os.WriteFile(script, []byte(body), 0o700); err != nil {
		t.Fatal(err)
	}
	r := New(&keep.Keeper{Store: settings.Store{Folder: filepath.Join(dir, "cfg")}}, "test")
	for name, mode := range map[string]string{
		"quiet": "hang",
		"fail":  "fail",
	} {
		t.Run(name, func(t *testing.T) {
			job := agents.Job{
				Folder:  dir,
				Project: dir,
				Sandbox: protocol.SandboxOff,
				Kind:    settings.Kind{ID: "quill", Name: "Quill", Way: settings.WayReplies, Command: []string{script, mode}, Message: settings.OnInput},
			}
			var gotErr error
			_, err := r.Trial(t.Context(), job, func(string) {}, func(ctx context.Context, s *acp.Session, folder string) error {
				_, gotErr = once(ctx, s, job.Kind, "hi", 150*time.Millisecond)
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
			var no *acp.Wrong
			if !errors.As(gotErr, &no) {
				t.Fatalf("expected *acp.Wrong, got %v", gotErr)
			}
			if strings.Contains(no.Error(), "MESSAGE-TEXT-456") || strings.Contains(no.Error(), "SECRET-KEY-123") {
				t.Errorf("stdout leaked into error: %s", no.Error())
			}
			if !strings.Contains(no.Printed, "MESSAGE-TEXT-456") || !strings.Contains(no.Printed, "SECRET-KEY-123") {
				t.Errorf("stdout missing from Printed: %q", no.Printed)
			}
		})
	}
}
