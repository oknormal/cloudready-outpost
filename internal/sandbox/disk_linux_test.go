package sandbox

import (
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"testing"
)

// An agent that filled the disk has to be able to clean up. This runs itself again with a small disk, which needs no rights.
func TestAFullDisk(t *testing.T) {
	const name = "OUTPOST_TEST_SMALL_DISK"
	small := os.Getenv(name)
	if small == "" {
		needs(t)
		small = t.TempDir()
		if out, err := exec.Command("unshare", "-rm", "mount", "-t", "tmpfs", "none", small).CombinedOutput(); err != nil {
			leaveOut(t, "no small disk can be made here: "+string(out))
		}
		cmd := exec.Command("unshare", "-rm", "sh", "-c", `mount -t tmpfs -o size=40m none "$0" && exec unshare -U --map-user="$1" --map-group="$2" "$3" -test.run='^TestAFullDisk$' -test.v`,
			small, strconv.Itoa(os.Getuid()), strconv.Itoa(os.Getgid()), os.Args[0])
		cmd.Env = append(os.Environ(), name+"="+small, "TMPDIR="+small, "OUTPOST_TEST_HELPER="+helper)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
		return
	}
	_, c := computer(t)
	a := start(t, c)
	write(t, c.Dir+"/tmp/mine", strings.Repeat("x", 1_000_000)) // not by a command, so that there is no count yet
	f, err := os.Create(small + "/other")
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range []int{1 << 20, 1 << 12, 1} {
		for err = nil; err == nil; {
			_, err = f.Write(make([]byte, n))
		}
	}
	f.Close()
	var disk syscall.Statfs_t
	if syscall.Statfs(small, &disk); disk.Bavail != 0 {
		t.Fatal("the disk isn't full:", disk.Bavail)
	}
	a.works("df /tmp")
	a.works("rm /tmp/mine")
	if n := a.box.Commands(); n != 2 { // one that isn't counted looks as if it went past the sandbox, and the agent is stopped
		t.Error("commands:", n)
	}
	a.works("echo more > /tmp/mine")
}
