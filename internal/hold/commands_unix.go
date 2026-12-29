//go:build !linux && !windows

package hold

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

func kill(pid int) { syscall.Kill(pid, syscall.SIGKILL) }

func processes(root int) Processes {
	// Each has its own line in both, because a program and its arguments can have spaces in them. "began" has five words
	list := func(what string) map[int]string {
		cmd := exec.Command("/bin/ps", "-axww", "-o", "pid=,"+what)
		cmd.Env = append(os.Environ(), "LC_ALL=C", "TZ=UTC")
		out, _ := cmd.Output()
		lines := map[int]string{}
		for line := range strings.Lines(string(out)) {
			number, rest, _ := strings.Cut(strings.TrimSpace(line), " ")
			if pid, err := strconv.Atoi(number); err == nil {
				lines[pid] = strings.TrimSpace(rest)
			}
		}
		if cmd.Process != nil {
			delete(lines, cmd.Process.Pid) // it lists itself too
		}
		return lines
	}
	all, parents := Processes{}, map[int]int{}
	programs, commands := list("comm="), list("args=")
	self, _ := os.Executable()
	for pid, line := range list("ppid=,stat=,lstart=") {
		f := strings.Fields(line)
		if len(f) < 7 || strings.HasPrefix(f[1], "Z") {
			continue
		}
		parents[pid], _ = strconv.Atoi(f[0])
		program, command := programs[pid], commands[pid]
		all[pid] = Process{parent: parents[pid], began: strings.Join(f[2:], " "), name: strings.TrimPrefix(filepath.Base(program), "-"),
			bridge: program == self && strings.HasPrefix(command, self+" "+bridge+" "),
			has:    func(own string) bool { return strings.Contains(" "+command+" ", " "+own+" ") }}
	}
	found := Processes{}
	for _, pid := range tree(root, parents) {
		found[pid] = all[pid]
	}
	return found
}
