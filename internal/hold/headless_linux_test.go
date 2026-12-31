package hold

import (
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"syscall"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/fake"
)

func headless() bool { return len(os.Args) > 1 && os.Args[1] == "headless-agent" }

func init() {
	if headless() {
		runtime.LockOSThread() // so that main has the first thread
	}
}

// The first thread of a program ends before the others, such as when it is killed. It looks like one that ended then, and still has what it started.
func TestOneWithoutItsFirstThread(t *testing.T) {
	self, _ := os.Executable()
	cmd := exec.Command(self, "headless-agent")
	out, _ := cmd.StdoutPipe()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer cmd.Process.Kill()
	var sleeper int
	if _, err := fmt.Fscan(out, &sleeper); err != nil {
		t.Fatal(err)
	}
	defer syscall.Kill(sleeper, syscall.SIGKILL)
	state := func() string {
		data, _ := os.ReadFile(fmt.Sprintf("/proc/%d/stat", cmd.Process.Pid))
		var pid int
		var name, is string
		fmt.Sscan(string(data), &pid, &name, &is)
		return is
	}
	fake.Eventually(t, "its first thread is over", func() bool { return state() == "Z" })
	for what, found := range map[string]map[int]bool{"below": set(below(os.Getpid())), "Now": set(keys(Now(os.Getpid())))} {
		if !found[cmd.Process.Pid] || !found[sleeper] {
			t.Errorf("%s: %v, without %d or %d", what, found, cmd.Process.Pid, sleeper)
		}
	}
}

func set(all []int) map[int]bool {
	is := map[int]bool{}
	for _, pid := range all {
		is[pid] = true
	}
	return is
}

func keys(p Processes) (all []int) {
	for pid := range p {
		all = append(all, pid)
	}
	return all
}

func headlessAgent(self string) {
	cmd := exec.Command(self, "sleeper")
	cmd.Start()
	fmt.Println(cmd.Process.Pid)
	syscall.RawSyscall(syscall.SYS_EXIT, 0, 0, 0) // only this thread
}
