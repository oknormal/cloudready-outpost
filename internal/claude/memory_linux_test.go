package claude

import (
	"context"
	"strings"
	"testing"

	desk "github.com/oknormal/cloudready-outpost/internal/computer"
	"github.com/oknormal/cloudready-outpost/internal/memory"
)

// MoreMemory is for a person who allows it.
func (h *host) MoreMemory(_ context.Context, limit int64, _ string) (string, error) {
	h.memory.Raise("start_1", limit)
	return "The person allowed it.", nil
}

// A real agent with commands that use too much: in its group, with and without the sandbox.
func TestACommandWithTooMuchMemory(t *testing.T) {
	for name, boxed := range map[string]bool{"in the sandbox": true, "without": false} {
		t.Run(name, func(t *testing.T) {
			r := computer(t, boxed)
			guard := memory.New(self, desk.Memory)
			guard.Open(r.Log, nil)
			if !guard.State().Fixed {
				leaveOut(t, guard.State().Lacks)
			}
			over := make(chan struct{})
			ctx, end := context.WithCancel(context.Background())
			go func() { defer close(over); guard.Run(ctx) }()
			t.Cleanup(func() { end(); <-over })
			guard.Set(memory.Limits{All: 800 * memory.MB, Each: 200 * memory.MB})
			r.runner.Keeper.Memory, r.memory = guard, guard
			r.start()
			if said := r.run("head -c 400M /dev/zero | tail -c 400M | wc -c"); strings.Contains(said, "419430400") {
				t.Fatalf("nothing held it: %s", said)
			}
			r.eventually("it hears of it", func() bool { return strings.Contains(r.file("heard"), "was ended because of its memory") })
			if heard := r.file("heard"); !strings.Contains(heard, "200 MB") || !strings.Contains(heard, memory.Tool) {
				t.Error(heard)
			}
			if said := r.run("echo it goes on"); said != "it goes on\n" {
				t.Error(said)
			}
			if said, ok := r.tool(memory.Tool, map[string]any{"gigabytes": 0.6, "reason": "one large file"}); !ok || said != "The person allowed it." {
				t.Fatal(said)
			}
			if said := r.run("head -c 400M /dev/zero | tail -c 400M | wc -c"); said != "419430400\n" {
				t.Error(said)
			}
			if boxed { // it can't get out of its group
				if said := r.run("echo $$ > /sys/fs/cgroup/cgroup.procs; ls /sys/fs/cgroup/user.slice 2>&1 | head -1"); !strings.Contains(said, "FAILED") && !strings.Contains(said, "denied") && !strings.Contains(said, "Read-only") && !strings.Contains(said, "No such file") {
					t.Error(said)
				}
			}
		})
	}
}
