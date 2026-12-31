package hold

import (
	"bytes"
	"os"
	"strconv"
	"strings"
	"syscall"
)

// adopt makes this program the parent of what the agent starts and leaves alone, so that it is found again.
func adopt() {
	const setChildSubreaper = 36
	syscall.RawSyscall(syscall.SYS_PRCTL, setChildSubreaper, 1, 0)
}

// belowOf gives what finds all that the agent started. adopt is enough for that here.
func belowOf(int) func(root int) []int { return below }

func below(root int) []int {
	parents := map[int]int{}
	for pid, p := range alive() {
		parents[pid] = p.parent
	}
	return tree(root, parents)
}

// alive are all processes that run. One with several threads can look as if it ended while some of them still run, and until the last one did, what it started
// has it as its parent. So it is one of them, and the parent of a process here is the next one above that runs.
func alive() Processes {
	entries, _ := os.ReadDir("/proc")
	all, ended := Processes{}, map[int]int{}
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		data, _ := os.ReadFile("/proc/" + e.Name() + "/stat")
		// "12 (name) S 7 …", and a name can have anything in it
		from, to := bytes.IndexByte(data, '('), bytes.LastIndexByte(data, ')')
		if from < 0 || to < from {
			continue
		}
		f := strings.Fields(string(data[to+1:]))
		if len(f) < 20 {
			continue
		}
		parent, _ := strconv.Atoi(f[1])
		if threads, _ := strconv.Atoi(f[17]); f[0] == "Z" && threads < 2 {
			ended[pid] = parent
			continue
		}
		all[pid] = Process{name: string(data[from+1 : to]), began: f[19], parent: parent}
	}
	for pid, p := range all {
		for range ended {
			up, is := ended[p.parent]
			if !is {
				break
			}
			p.parent = up
		}
		all[pid] = p
	}
	return all
}
