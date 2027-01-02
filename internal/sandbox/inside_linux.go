// All in here runs as a program of its own, in or around the box, started by this same program. See Hook.

package sandbox

import (
	"bytes"
	"cmp"
	"context"
	"encoding/gob"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"

	"github.com/oknormal/cloudready-outpost/internal/docker"
)

// pass gives what comes to the port to what answers outside of the box, such as a filter.
func pass(way string, port int) error {
	l, err := net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		return err
	}
	go func() {
		for {
			here, err := l.Accept()
			if err != nil {
				time.Sleep(50 * time.Millisecond) // Such as too many files
				continue
			}
			go func() {
				defer here.Close()
				there, err := net.Dial("unix", way)
				if err != nil {
					return
				}
				defer there.Close()
				done := make(chan struct{})
				go func() {
					defer close(done)
					io.Copy(there, here)
					there.(*net.UnixConn).CloseWrite()
				}()
				io.Copy(here, there)
				here.(*net.TCPConn).CloseWrite()
				<-done
			}()
		}
	}()
	return nil
}

func insideWatch() error {
	const process = 3
	go func() {
		io.Copy(io.Discard, os.Stdin)
		syscall.Syscall6(424 /* pidfd_send_signal */, process, uintptr(syscall.SIGKILL), 0, 0, 0, 0)
		os.Exit(0)
	}()
	// Until the agent ended by itself
	poll := struct {
		fd              int32
		events, revents int16
	}{fd: process, events: 1 /* POLLIN */}
	for {
		_, _, e := syscall.Syscall6(syscall.SYS_PPOLL, uintptr(unsafe.Pointer(&poll)), 1, 0, 0, 0, 0)
		if e != syscall.EINTR {
			return nil
		}
	}
}

// --- What runs inside ---

func runInside(mode string, args []string) error {
	switch mode {
	case "sandbox-net":
		return insideNet(args[0], args[1:])
	case "sandbox-outer":
		return insideOuter(args[0], args[1:])
	case "sandbox-keep":
		return insideKeep(args[0])
	case "sandbox-hold":
		return insideHold()
	case "sandbox-enter":
		return insideEnter()
	case "sandbox-check":
		return check(args)
	case "sandbox-watch":
		return insideWatch()
	case "sandbox-try":
		return insideTry(context.Background(), args[0], args[1])
	}
	return errors.New("unknown")
}

// clean is for what starts between the agent and a box. None of what a project set may have a say there.
var clean = []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin", "LANG=C"}

func insideNet(dir string, argv []string) error {
	in, err := load(filepath.Join(dir, "box.gob"))
	if err != nil {
		return err
	}
	for _, a := range in.Unreachable {
		family := "-4"
		if strings.Contains(a, ":") {
			family = "-6"
			if _, err := os.Stat("/proc/net/if_inet6"); err != nil {
				continue
			}
		}
		cmd := exec.Command(in.IP, family, "route", "replace", "unreachable", a, "metric", "1")
		cmd.Env = clean
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("can't close %s: %s", a, bytes.TrimSpace(out))
		}
	}
	args := slices.Concat([]string{in.Bwrap}, in.Outer, []string{"--chdir", in.Start, "--", self, "sandbox-outer", dir}, argv)
	keeper, err := in.Mounts.make(dir)
	if err != nil {
		return err
	}
	// sandbox-outer gets it with this number
	if err := unix.Dup3(int(keeper.Fd()), keeperFile, 0); err != nil && int(keeper.Fd()) != keeperFile {
		return err
	}
	unix.FcntlInt(keeperFile, unix.F_SETFD, 0)
	// The keys that the person's session keeps in Linux, such as a login of Kerberos, aren't for the agent. From here on there is an empty place for them.
	// Where Linux has none or doesn't allow this, nothing is there
	runtime.LockOSThread() // it counts for the thread that becomes the next program
	unix.KeyctlInt(unix.KEYCTL_JOIN_SESSION_KEYRING, 0, 0, 0, 0)
	return syscall.Exec(in.Bwrap, args, os.Environ())
}

func insideOuter(dir string, argv []string) error {
	in, err := load(filepath.Join(dir, "box.gob"))
	if err != nil {
		return err
	}
	if len(argv) == 0 {
		return errors.New("no agent")
	}
	syscall.CloseOnExec(keeperFile)
	go lost(os.NewFile(keeperFile, "keeper"))
	for _, p := range in.Settings {
		if exists(p) {
			return fmt.Errorf("the agent could open %s. So it isn't started", p)
		}
	}
	if in.ReadOnly && unix.Access(in.Start, unix.W_OK) == nil {
		return errors.New("the agent could write to its folder. So it isn't started")
	}
	if in.Own {
		if routes() {
			return errors.New("the agent could reach the internet without the filter. So it isn't started")
		}
		if err := pass(ownWay, wayPort); err != nil {
			return err
		}
		if err := answers(wayPort); err != nil {
			return err
		}
	}
	infoR, infoW, err := os.Pipe()
	if err != nil {
		return err
	}
	readyR, readyW, err := os.Pipe()
	if err != nil {
		return err
	}
	runtime.LockOSThread() // For --die-with-parent of bwrap, as in starter
	hold := exec.Command(in.Bwrap, slices.Concat(in.Inner, []string{"--as-pid-1", "--info-fd", "3", "--", self, "sandbox-hold", "4"})...)
	hold.Env, hold.Stderr, hold.ExtraFiles = clean, os.Stderr, []*os.File{infoW, readyW}
	if err := hold.Start(); err != nil {
		return err
	}
	infoW.Close()
	readyW.Close()
	var info struct {
		Pid int `json:"child-pid"`
	}
	if err := json.NewDecoder(infoR).Decode(&info); err != nil {
		return errors.New("the box for commands didn't start")
	}
	if n, _ := readyR.Read(make([]byte, 1)); n != 1 {
		return errors.New("the box for commands didn't open")
	}
	if err := os.WriteFile(filepath.Join(dir, "holder"), []byte(strconv.Itoa(info.Pid)), 0o600); err != nil {
		return err
	}
	// In the way that the agent will use, and in the same box
	data, err := encode(in)
	if err != nil {
		return err
	}
	probe := exec.Command(in.Prefix, self, "sandbox-check", "-")
	probe.Stdin = bytes.NewReader(data)
	if out, err := probe.CombinedOutput(); err != nil {
		return errors.New(strings.TrimPrefix(cmp.Or(string(bytes.TrimSpace(out)), err.Error()), said))
	}
	os.Truncate(filepath.Join(dir, "used"), 0)

	agent := exec.Command(argv[0], argv[1:]...)
	agent.Stdin, agent.Stdout, agent.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := agent.Start(); err != nil {
		return err
	}
	os.Stdin.Close()
	os.Stdout.Close()
	if err := os.WriteFile(filepath.Join(dir, "state"), []byte("ok"), 0o600); err != nil {
		return err
	}
	go func() { // Without the inner box no command runs any more, so the agent is of no use
		hold.Wait()
		os.Exit(125)
	}()
	agent.Wait()
	status := agent.ProcessState.Sys().(syscall.WaitStatus)
	if status.Signaled() {
		os.Exit(128 + int(status.Signal()))
	}
	os.Exit(status.ExitStatus())
	return nil
}

// insideHold is the first process of the inner box. Commands can't end it, and it has to clean up after those that ended.
func insideHold() error {
	syscall.Close(3) // bwrap mostly has closed it already. Later, the number can be that of something else
	child := make(chan os.Signal, 1)
	signal.Notify(child, syscall.SIGCHLD)
	if exists(commandsWay) {
		if err := pass(commandsWay, wayPort); err != nil {
			return err
		}
	}
	if exists(browserWay) {
		if err := pass(browserWay, BrowserPort); err != nil {
			return err
		}
	}
	if exists(doorWay) {
		if err := holdDoor(); err != nil {
			return err
		}
	}
	ready := os.NewFile(4, "ready")
	ready.WriteString(".")
	ready.Close()
	for range child {
		for {
			if pid, err := syscall.Wait4(-1, nil, syscall.WNOHANG, nil); pid <= 0 || err != nil {
				break
			}
		}
	}
	return nil
}

func (in *inside) enter(p payload) error {
	data, err := encode(p)
	if err != nil {
		return err
	}
	// In memory, because a command has to run when the disk is full too: it can be the one that makes room. It stays open at exec
	fd, err := unix.MemfdCreate("command", 0)
	if err != nil {
		return err
	}
	f := os.NewFile(uintptr(fd), "command")
	if _, err := f.Write(data); err != nil {
		return err
	}
	if _, err := f.Seek(0, 0); err != nil {
		return err
	}
	then := []string{self, "sandbox-enter", strconv.Itoa(fd)}
	os.Args = nil
	pid, err := os.ReadFile(filepath.Join(in.Dir, "holder"))
	if err != nil {
		return err
	}
	args := []string{in.Nsenter, "--target", string(pid), "--user", "--mount", "--pid", "--ipc", "--uts", "--preserve-credentials"}
	if in.Net {
		args = append(args, "--net")
	}
	err = syscall.Exec(in.Nsenter, slices.Concat(args, []string{"--"}, then), clean)
	runtime.KeepAlive(f) // Go closes a file that nothing uses any more
	return err
}

// insideEnter is the last step before a command: it is in the box already.
func insideEnter() error {
	fd, err := strconv.Atoi(os.Args[2])
	if err != nil {
		return err
	}
	f := os.NewFile(uintptr(fd), "command")
	var p payload
	if err := gob.NewDecoder(f).Decode(&p); err != nil {
		return err
	}
	f.Close()
	p.Env = append(p.Env, docker.Began+"="+strconv.Itoa(os.Getpid())) // which stays the same for the program that this becomes
	return p.exec()
}

func (p payload) exec() (err error) {
	if err := os.Chdir(p.Cwd); err != nil {
		return fmt.Errorf("commands can't be in %s", p.Cwd)
	}
	runtime.LockOSThread()
	const setNoNewPrivs = 38
	if _, _, e := syscall.RawSyscall(syscall.SYS_PRCTL, setNoNewPrivs, 1, 0); e != 0 {
		return e
	}
	if p.Program == "" {
		for _, e := range p.Env {
			if path, ok := strings.CutPrefix(e, "PATH="); ok {
				os.Setenv("PATH", path)
			}
		}
		if p.Program, err = exec.LookPath(p.Argv[0]); err != nil {
			return err
		}
	}
	return syscall.Exec(p.Program, p.Argv, p.Env)
}
