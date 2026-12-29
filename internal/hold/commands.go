package hold

import "slices"

// bridge is the word with which this program serves the tools of Outpost to an agent. See the package bridge.
const bridge = "bridge"

// Processes are some of those that an agent started. With them, its commands are found where only the agent knows them: when the person stops it, not every agent
// also ends what it runs.
//
//	before := hold.Now(pid)          // at the start of a turn
//	running := before.Since(pid, …)  // when it is stopped
//	running.End(pid)                 // when the agent had time to end them
type Processes map[int]Process

// Process is one that runs. The number alone can be that of another one later.
type Process struct {
	parent int
	began  string
	name   string
	bridge bool                      // it is this program, as what serves the tools of Outpost
	has    func(program string) bool // whether that is in its command
}

// Now are all that run below this one.
func Now(root int) Processes { return processes(root) }

// IntoBox are the programs that a command in the sandbox begins with, while it runs.
var IntoBox = []string{"bash", "sh", "dash", "zsh", "ksh", "fish", "git", "nsenter", "bwrap", "cmd", "pwsh", "powershell"}

// Since gives what began after `before`, with all that it started. With names, only programs with one of these count. What serves the tools of Outpost isn't one,
// and neither is another part of the agent, whose program is `own`.
func (before Processes) Since(root int, own string, names ...string) Processes {
	now, found := processes(root), Processes{}
	parents := map[int]int{}
	for pid, p := range now {
		parents[pid] = p.parent
	}
	for pid, p := range now {
		if before[pid].began == p.began || len(names) > 0 && !slices.Contains(names, p.name) {
			continue
		}
		all := append(tree(pid, parents), pid)
		if slices.ContainsFunc(all, func(pid int) bool {
			return now[pid].bridge || now[pid].has(own)
		}) {
			continue
		}
		for _, pid := range all {
			found[pid] = now[pid]
		}
	}
	return found
}

// End ends those that still run, with what they started since.
func (p Processes) End(root int) (ended int) {
	now := processes(root)
	parents := map[int]int{}
	for pid, one := range now {
		parents[pid] = one.parent
	}
	gone := map[int]bool{}
	for pid, one := range p {
		if now[pid].began != one.began {
			continue
		}
		for _, pid := range append(tree(pid, parents), pid) {
			if !gone[pid] {
				gone[pid] = true
				kill(pid)
			}
		}
	}
	return len(gone)
}

// tree gives all that come from a process, when parents has the parent of each.
func tree(root int, parents map[int]int) (all []int) {
	for pid := range parents {
		seen := 0
		for up := pid; up > 1 && seen < 1000; up = parents[up] {
			if up == root {
				if pid != root {
					all = append(all, pid)
				}
				break
			}
			seen++
		}
	}
	return all
}
