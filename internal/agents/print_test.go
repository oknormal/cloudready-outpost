package agents

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

func TestPrintFollowsPATHChanges(t *testing.T) {
	name := "quill"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	kind := settings.Kind{Command: []string{"quill", "--literal=$(arg)"}}
	var before settings.Tested
	root := t.TempDir()
	for _, dir := range []string{"first", "second"} {
		bin := filepath.Join(root, dir)
		if err := os.MkdirAll(bin, 0o700); err != nil {
			t.Fatal(err)
		}
		program := filepath.Join(bin, name)
		if err := os.WriteFile(program, []byte("test executable"), 0o700); err != nil {
			t.Fatal(err)
		}
		t.Setenv("PATH", bin)
		got, err := Print(kind, protocol.SandboxOff)
		if err != nil || got.Program != program {
			t.Fatalf("fingerprint: %+v, %v", got, err)
		}
		if before.Program != "" && !Elsewhere(before, got) {
			t.Fatal("PATH change did not invalidate tested location")
		}
		before = got
	}
	if kind.Command[0] != "quill" {
		t.Fatal("fingerprinting changed stored command")
	}
}
