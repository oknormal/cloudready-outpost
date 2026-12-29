package hold

import (
	"fmt"
	"os"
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
		args, _ := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid))
		p.args = strings.Split(strings.TrimSuffix(string(args), "\x00"), "\x00")
		found[pid] = p
	}
	return found
}
