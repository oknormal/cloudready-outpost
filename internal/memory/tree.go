package memory

import "slices"

// tree gives a process with all that come from it, when parents has the parent of each.
func tree(root int, parents map[int]int) (all []int) {
	below := map[int][]int{}
	for pid, parent := range parents {
		if pid != parent {
			below[parent] = append(below[parent], pid)
		}
	}
	if _, there := parents[root]; !there {
		return nil
	}
	seen := map[int]bool{root: true}
	for all = []int{root}; len(below) > 0; {
		n := len(all)
		for _, pid := range all {
			for _, child := range below[pid] {
				if !seen[child] {
					seen[child] = true
					all = append(all, child)
				}
			}
			delete(below, pid)
		}
		if len(all) == n {
			break
		}
	}
	return all
}

// withAgent makes sure that there is a program which is the agent. When nothing says which, it is the one that was started by what holds it.
func withAgent(all []process) []process {
	if slices.ContainsFunc(all, func(p process) bool { return p.part && !p.between }) {
		return all
	}
	holds := map[int]bool{}
	for _, p := range all {
		holds[p.pid] = p.between
	}
	for i, p := range all {
		if !p.between && holds[p.parent] {
			all[i].part = true
		}
	}
	return all
}
