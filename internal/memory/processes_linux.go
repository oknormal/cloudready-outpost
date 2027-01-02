package memory

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
)

// pipes are what the program of an agent reads from Outpost and writes to it. Only the agent has them, and never a command that it runs: so they say which
// process is the agent, also in the sandbox and when its program is started by another one.
type pipes []uint64

func pipesOf(cmd *exec.Cmd) (all pipes) {
	for _, one := range []any{cmd.Stdin, cmd.Stdout} {
		if file, is := one.(*os.File); is && file != nil {
			if info, err := file.Stat(); err == nil && info.Mode()&os.ModeNamedPipe != 0 {
				all = append(all, info.Sys().(*syscall.Stat_t).Ino)
			}
		}
	}
	return all
}

func (pipes) close() {}

// has says whether a process has one of them as its input or output.
func (p pipes) has(pid int) bool {
	for _, n := range []int{0, 1} {
		if info, err := os.Stat(fmt.Sprintf("/proc/%d/fd/%d", pid, n)); err == nil && slices.Contains(p, info.Sys().(*syscall.Stat_t).Ino) {
			return true
		}
	}
	return false
}

// between are the programs that only hold an agent, next to Outpost itself.
var between = []string{"bwrap", "pasta", "pasta.avx2", "passt", "passt.avx2"}

// listed are all that run, which is only read for an agent without a group.
type listed struct{ parents map[int]int }

func lists() *listed { return &listed{} }

func (l *listed) below(root int) (pids []int) {
	if l.parents == nil {
		l.parents = map[int]int{}
		entries, _ := os.ReadDir("/proc")
		for _, e := range entries {
			if pid, err := strconv.Atoi(e.Name()); err == nil {
				if _, parent, _, ok := stat(pid); ok {
					l.parents[pid] = parent
				}
			}
		}
	}
	return tree(root, l.parents)
}

// of gives what runs for an agent.
func (l *listed) of(in *folder, roots []root, self string) (all []process) {
	var pids []int
	if in != nil {
		pids = in.all()
	} else {
		for _, r := range roots {
			pids = append(pids, l.below(r.pid)...)
		}
	}
	for _, pid := range pids {
		name, parent, began, ok := stat(pid)
		if !ok {
			continue
		}
		p := process{pid: pid, parent: parent, began: began}
		program, _ := os.Readlink(fmt.Sprintf("/proc/%d/exe", pid))
		program = strings.TrimSuffix(program, " (deleted)") // Outpost was updated since
		p.between = program == self || slices.Contains(between, filepath.Base(program))
		p.name = called(name, strings.Split(strings.TrimSuffix(read(fmt.Sprintf("/proc/%d/cmdline", pid)), "\x00"), "\x00"))
		for line := range strings.Lines(read(fmt.Sprintf("/proc/%d/status", pid))) {
			for _, kind := range []string{"RssAnon:", "RssShmem:", "VmSwap:"} {
				if value, is := strings.CutPrefix(line, kind); is {
					kb, _ := strconv.ParseInt(strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(value), "kB")), 10, 64)
					p.use += kb << 10
				}
			}
		}
		p.part = p.between || slices.ContainsFunc(roots, func(r root) bool { return r.pid == pid || r.pipes.has(pid) })
		all = append(all, p)
	}
	return withAgent(all)
}

// stat gives the name, the parent and the start of a process that runs.
func stat(pid int) (name string, parent int, began string, ok bool) {
	data, _ := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	from, to := bytes.IndexByte(data, '('), bytes.LastIndexByte(data, ')')
	if from < 0 || to < from {
		return "", 0, "", false
	}
	f := strings.Fields(string(data[to+1:]))
	if len(f) < 20 || f[0] == "Z" {
		return "", 0, "", false
	}
	parent, _ = strconv.Atoi(f[1])
	return string(data[from+1 : to]), parent, f[19], true
}

// kill ends one, when it is still the same.
func kill(p process) bool {
	if _, _, began, ok := stat(p.pid); !ok || began != p.began {
		return false
	}
	return syscall.Kill(p.pid, syscall.SIGKILL) == nil
}

// below says whether a process comes from one of these.
func below(pid int, roots []root) bool {
	for range 1000 {
		if slices.ContainsFunc(roots, func(r root) bool { return r.pid == pid }) {
			return true
		}
		_, parent, _, ok := stat(pid)
		if !ok || parent <= 1 {
			return false
		}
		pid = parent
	}
	return false
}
