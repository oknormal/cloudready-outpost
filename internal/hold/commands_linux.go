package hold

import (
	"bytes"
	"fmt"
	"os"
	"strconv"
	"strings"
	"syscall"
)

func kill(pid int) { syscall.Kill(pid, syscall.SIGKILL) }

func processes(root int) Processes {
	entries, _ := os.ReadDir("/proc")
	all, parents := Processes{}, map[int]int{}
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		data, _ := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
		from, to := bytes.IndexByte(data, '('), bytes.LastIndexByte(data, ')')
		if from < 0 || to < from {
			continue
		}
		f := strings.Fields(string(data[to+1:])) // see below
		if len(f) < 20 || f[0] == "Z" {
			continue
		}
		p := Process{name: string(data[from+1 : to]), began: f[19]}
		p.parent, _ = strconv.Atoi(f[1])
		all[pid], parents[pid] = p, p.parent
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
