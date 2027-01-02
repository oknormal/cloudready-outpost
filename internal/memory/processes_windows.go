package memory

import (
	"os/exec"
	"slices"
	"strconv"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// pipes is a job with the agent and all that it starts. It has no limit: in a job, what wants too much gets nothing, which can be the agent as well as its
// command. It only says who belongs to the agent, because the number of a parent can be that of another program by then.
type pipes struct{ job windows.Handle }

func pipesOf(cmd *exec.Cmd) pipes {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return pipes{}
	}
	process, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(cmd.Process.Pid))
	if err == nil {
		err = windows.AssignProcessToJobObject(job, process)
		windows.CloseHandle(process)
	}
	if err != nil {
		windows.CloseHandle(job)
		return pipes{}
	}
	return pipes{job}
}

func (p pipes) close() {
	if p.job != 0 {
		windows.CloseHandle(p.job)
	}
}

// has gives the numbers of all in the job.
func (p pipes) has() (pids []int) {
	if p.job == 0 {
		return nil
	}
	var list struct { // JOBOBJECT_BASIC_PROCESS_ID_LIST
		assigned, listed uint32
		pids             [4096]uintptr
	}
	err := windows.QueryInformationJobObject(p.job, windows.JobObjectBasicProcessIdList, uintptr(unsafe.Pointer(&list)), uint32(unsafe.Sizeof(list)), nil)
	if err != nil && err != windows.ERROR_MORE_DATA {
		return nil
	}
	for _, pid := range list.pids[:min(int(list.listed), len(list.pids))] {
		pids = append(pids, int(pid))
	}
	return pids
}

type listed struct{}

func lists() *listed { return &listed{} }

// early is how long after its start all that an agent starts is a part of it. Nothing else says that here.
const early = 5 * time.Second

func (l *listed) of(_ *folder, roots []root, self string) (all []process) {
	for _, r := range roots {
		for _, pid := range r.pipes.has() {
			p, program, ok := look(pid)
			if !ok {
				continue
			}
			p.between = program == self
			if time.Since(r.since) < early {
				r.parts[pid] = p.began
			}
			p.part = p.between || pid == r.pid || r.parts[pid] == p.began
			all = append(all, p)
		}
	}
	return withAgent(all)
}

var memoryOf = windows.NewLazySystemDLL("kernel32.dll").NewProc("K32GetProcessMemoryInfo")

func look(pid int) (p process, program string, ok bool) {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return p, "", false
	}
	defer windows.CloseHandle(h)
	name, size := make([]uint16, 1024), uint32(1024)
	if windows.QueryFullProcessImageName(h, 0, &name[0], &size) == nil {
		program = windows.UTF16ToString(name[:size])
	}
	var made, ended, kernel, user windows.Filetime
	if windows.GetProcessTimes(h, &made, &ended, &kernel, &user) != nil {
		return p, "", false
	}
	var m struct { // PROCESS_MEMORY_COUNTERS
		size, faults                                                                 uint32
		mostSet, set, mostPaged, paged, mostNonPaged, nonPaged, private, mostPrivate uintptr
	}
	m.size = uint32(unsafe.Sizeof(m))
	if done, _, _ := memoryOf.Call(uintptr(h), uintptr(unsafe.Pointer(&m)), uintptr(m.size)); done == 0 {
		return p, "", false
	}
	return process{pid: pid, began: strconv.FormatInt(made.Nanoseconds(), 10), name: called(program, []string{program}), use: int64(m.private)}, program, true
}

// kill ends one, when it is still the same.
func kill(p process) bool {
	h, err := windows.OpenProcess(windows.PROCESS_TERMINATE|windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(p.pid))
	if err != nil {
		return false
	}
	defer windows.CloseHandle(h)
	var made, ended, kernel, user windows.Filetime
	if windows.GetProcessTimes(h, &made, &ended, &kernel, &user) != nil || strconv.FormatInt(made.Nanoseconds(), 10) != p.began {
		return false
	}
	return windows.TerminateProcess(h, 137) == nil
}

func below(pid int, roots []root) bool {
	return slices.ContainsFunc(roots, func(r root) bool { return slices.Contains(r.pipes.has(), pid) })
}
