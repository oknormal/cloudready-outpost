package hold

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"syscall"
)

func kill(pid int) { syscall.Kill(pid, syscall.SIGKILL) }

func processes(root int) Processes {
	all, parents := alive(), map[int]int{}
	for pid, p := range all {
		parents[pid] = p.parent
	}
	found := Processes{}
	for _, pid := range tree(root, parents) {
		p := all[pid]
		line, _ := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid))
		args := strings.Split(strings.TrimSuffix(string(line), "\x00"), "\x00")
		p.bridge = len(args) == 3 && args[1] == bridge
		p.has = func(program string) bool { return slices.Contains(args, program) }
		found[pid] = p
	}
	return found
}
