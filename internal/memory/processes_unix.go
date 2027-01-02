//go:build !linux && !windows

package memory

import (
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

type pipes struct{}

func pipesOf(*exec.Cmd) pipes { return pipes{} }
func (pipes) close()          {}

// listed are all that run, as ps says it, which is only asked when there is an agent.
type listed struct {
	asked   bool
	all     map[int]process
	parents map[int]int
	program map[int]string
}

func lists() *listed { return &listed{} }

func (l *listed) ask() {
	if l.asked {
		return
	}
	l.asked, l.all, l.parents, l.program = true, map[int]process{}, map[int]int{}, map[int]string{}
	cmd := exec.Command("/bin/ps", "-axww", "-o", "pid=,ppid=,rss=,stat=,lstart=,comm=")
	cmd.Env = append(os.Environ(), "LC_ALL=C", "TZ=UTC")
	out, _ := cmd.Output()
	for line := range strings.Lines(string(out)) {
		p, program, ok := fromPS(line)
		if !ok || cmd.Process != nil && p.pid == cmd.Process.Pid {
			continue
		}
		l.all[p.pid], l.parents[p.pid], l.program[p.pid] = p, p.parent, program
	}
}

// fromPS reads one line: the number, the parent, KB, how it is, five words for when it began, and the program, which can have spaces in it.
func fromPS(line string) (p process, program string, ok bool) {
	f := strings.Fields(line)
	if len(f) < 10 || strings.HasPrefix(f[3], "Z") {
		return p, "", false
	}
	p.pid, _ = strconv.Atoi(f[0])
	p.parent, _ = strconv.Atoi(f[1])
	kb, _ := strconv.ParseInt(f[2], 10, 64)
	p.use, p.began, program = kb<<10, strings.Join(f[4:9], " "), strings.Join(f[9:], " ")
	p.name = called(program, nil)
	if at := strings.LastIndexByte(p.name, '/'); at >= 0 {
		p.name = p.name[at+1:]
	}
	return p, program, p.pid > 0
}

// early is how long after its start all that an agent starts is a part of it. Nothing else says that here.
const early = 5 * time.Second

func (l *listed) of(_ *folder, roots []root, self string) (all []process) {
	for _, r := range roots {
		l.ask()
		for _, pid := range tree(r.pid, l.parents) {
			p := l.all[pid]
			p.between = l.program[pid] == self
			if time.Since(r.since) < early {
				r.parts[pid] = p.began
			}
			p.part = p.between || pid == r.pid || r.parts[pid] == p.began
			all = append(all, p)
		}
	}
	return withAgent(all)
}

// kill ends one. It was seen just now, so it is still the same.
func kill(p process) bool { return syscall.Kill(p.pid, syscall.SIGKILL) == nil }

func below(pid int, roots []root) bool {
	l := lists()
	l.ask()
	return slices.ContainsFunc(roots, func(r root) bool { return slices.Contains(tree(r.pid, l.parents), pid) })
}
