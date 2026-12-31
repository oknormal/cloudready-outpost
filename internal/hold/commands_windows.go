package hold

import (
	"os"
	"strconv"
	"strings"
	"syscall"
	"unsafe"
)

var (
	ntdll       = syscall.NewLazyDLL("ntdll.dll")
	information = ntdll.NewProc("NtQueryInformationProcess")
	fullName    = kernel32.NewProc("QueryFullProcessImageNameW")
)

func kill(pid int) {
	if process, err := syscall.OpenProcess(syscall.PROCESS_TERMINATE, false, uint32(pid)); err == nil {
		syscall.TerminateProcess(process, 1)
		syscall.CloseHandle(process)
	}
}

func processes(root int) Processes {
	list, err := syscall.CreateToolhelp32Snapshot(syscall.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil
	}
	defer syscall.CloseHandle(list)
	all, parents := Processes{}, map[int]int{}
	e := syscall.ProcessEntry32{}
	e.Size = uint32(unsafe.Sizeof(e))
	for err = syscall.Process32First(list, &e); err == nil; err = syscall.Process32Next(list, &e) {
		pid, name := int(e.ProcessID), strings.ToLower(syscall.UTF16ToString(e.ExeFile[:]))
		parents[pid] = int(e.ParentProcessID)
		all[pid] = Process{parent: parents[pid], name: strings.TrimSuffix(name, ".exe")}
	}
	self, _ := os.Executable()
	found := Processes{}
	for _, pid := range tree(root, parents) {
		p := all[pid]
		var program, line string
		p.began, program, line = started(pid)
		p.bridge = strings.EqualFold(program, self) && strings.Contains(line, " "+bridge+" ")
		p.has = func(own string) bool {
			return strings.EqualFold(program, own) || strings.Contains(strings.ToLower(line), strings.ToLower(own))
		}
		found[pid] = p
	}
	// The number of a parent that ended can be that of a later program. What it started is older than that
	for pid, p := range found {
		if up, ok := found[p.parent]; ok && older(p.began, up.began) {
			delete(found, pid)
		}
	}
	return found
}

func older(a, b string) bool {
	x, _ := strconv.ParseInt(a, 10, 64)
	y, _ := strconv.ParseInt(b, 10, 64)
	return x != 0 && x < y
}

// started says when a process began, of which program and with which command. All are empty for one that is closed to this program.
func started(pid int) (began, program, line string) {
	const limited = 0x1000
	process, err := syscall.OpenProcess(limited, false, uint32(pid))
	if err != nil {
		return "", "", ""
	}
	defer syscall.CloseHandle(process)
	var from, exit, kernel, user syscall.Filetime
	if syscall.GetProcessTimes(process, &from, &exit, &kernel, &user) == nil {
		began = strconv.FormatInt(from.Nanoseconds(), 10)
	}
	name, size := make([]uint16, 1<<15), uint32(1<<15)
	if ok, _, _ := fullName.Call(uintptr(process), 0, uintptr(unsafe.Pointer(&name[0])), uintptr(unsafe.Pointer(&size))); ok != 0 {
		program = syscall.UTF16ToString(name[:size])
	}
	// A UNICODE_STRING, with its text behind it
	const commandLine = 60
	text := make([]uintptr, 1<<16/unsafe.Sizeof(uintptr(0))+4)
	if status, _, _ := information.Call(uintptr(process), commandLine, uintptr(unsafe.Pointer(&text[0])), uintptr(len(text))*unsafe.Sizeof(text[0]), 0); status == 0 {
		length := int(*(*uint16)(unsafe.Pointer(&text[0]))) / 2
		if at := *(**uint16)(unsafe.Pointer(&text[1])); at != nil {
			line = syscall.UTF16ToString(unsafe.Slice(at, length))
		}
	}
	return began, program, line
}
